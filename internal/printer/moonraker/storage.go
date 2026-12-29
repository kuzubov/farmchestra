package moonraker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// The farm sees the Moonraker "gcodes" root as the printer storage ("/").

type mrFile struct {
	Path     string  `json:"path"`     // files/list: relative to the root
	Filename string  `json:"filename"` // directory listing
	Dirname  string  `json:"dirname"`
	Modified float64 `json:"modified"`
	Size     int64   `json:"size"`
}

type mrDiskUsage struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
}

func unixTime(f float64) time.Time {
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9))
}

func (d *Driver) storageHost() (string, error) {
	d.mu.Lock()
	host, online := d.host, d.online
	d.mu.Unlock()
	if !online {
		return "", printer.ErrOffline
	}
	return host, nil
}

// allFiles lists every file under gcodes (recursive), paths starting with "/".
func (d *Driver) allFiles(ctx context.Context, host string) ([]printer.FileEntry, error) {
	var r struct {
		Result []mrFile `json:"result"`
	}
	if err := d.getJSON(ctx, host, "/server/files/list?root=gcodes", &r); err != nil {
		return nil, err
	}
	out := make([]printer.FileEntry, 0, len(r.Result))
	for _, f := range r.Result {
		p := path.Clean("/" + f.Path)
		cat, prot := printer.Classify(p, false)
		out = append(out, printer.FileEntry{Path: p, Name: path.Base(p), Size: f.Size,
			Modified: unixTime(f.Modified), Category: cat, Protected: prot})
	}
	return out, nil
}

func (d *Driver) diskUsage(ctx context.Context, host string) (mrDiskUsage, error) {
	var r struct {
		Result struct {
			DiskUsage mrDiskUsage `json:"disk_usage"`
		} `json:"result"`
	}
	// Older Moonraker (Creality firmware) only has /server/files/directory.
	err := d.getJSON(ctx, host, "/server/files/directory?path=gcodes&extended=true", &r)
	return r.Result.DiskUsage, err
}

// ListFiles implements printer.Storage.
func (d *Driver) ListFiles(ctx context.Context, dir string) ([]printer.FileEntry, error) {
	host, err := d.storageHost()
	if err != nil {
		return nil, err
	}
	dir = path.Clean("/" + dir)
	var r struct {
		Result struct {
			Dirs  []mrFile `json:"dirs"`
			Files []mrFile `json:"files"`
		} `json:"result"`
	}
	q := url.Values{"path": {strings.TrimSuffix("gcodes"+dir, "/")}, "extended": {"true"}}
	if err := d.getJSON(ctx, host, "/server/files/directory?"+q.Encode(), &r); err != nil {
		return nil, err
	}
	all, err := d.allFiles(ctx, host)
	if err != nil {
		return nil, err
	}
	out := []printer.FileEntry{}
	for _, sd := range r.Result.Dirs {
		p := path.Join(dir, sd.Dirname)
		cat, prot := printer.Classify(p, true)
		var size int64
		for _, f := range all {
			if strings.HasPrefix(f.Path, p+"/") {
				size += f.Size
			}
		}
		out = append(out, printer.FileEntry{Path: p, Name: sd.Dirname, Dir: true, Size: size,
			Modified: unixTime(sd.Modified), Category: cat, Protected: prot})
	}
	for _, f := range r.Result.Files {
		p := path.Join(dir, f.Filename)
		cat, prot := printer.Classify(p, false)
		out = append(out, printer.FileEntry{Path: p, Name: f.Filename, Size: f.Size,
			Modified: unixTime(f.Modified), Category: cat, Protected: prot})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Modified.After(out[j].Modified)
	})
	return out, nil
}

// ScanStorage implements printer.Storage.
func (d *Driver) ScanStorage(ctx context.Context) (printer.StorageUsage, error) {
	host, err := d.storageHost()
	if err != nil {
		return printer.StorageUsage{}, err
	}
	files, err := d.allFiles(ctx, host)
	if err != nil {
		return printer.StorageUsage{}, err
	}
	u := printer.StorageUsage{Total: -1, Free: -1, Files: len(files), Categories: printer.SumCategories(files), ScannedAt: time.Now()}
	for _, f := range files {
		u.Used += f.Size
	}
	if du, err := d.diskUsage(ctx, host); err == nil && du.Total > 0 {
		u.Total, u.Used, u.Free = du.Total, du.Used, du.Free
	}
	return u, nil
}

// Tree implements printer.Storage.
func (d *Driver) Tree(ctx context.Context, dir string) ([]printer.FileEntry, error) {
	host, err := d.storageHost()
	if err != nil {
		return nil, err
	}
	all, err := d.allFiles(ctx, host)
	if err != nil {
		return nil, err
	}
	dir = path.Clean("/" + dir)
	out := []printer.FileEntry{}
	for _, f := range all {
		if dir == "/" || strings.HasPrefix(f.Path, dir+"/") {
			out = append(out, f)
		}
	}
	return out, nil
}

// Download implements printer.Storage.
func (d *Driver) Download(ctx context.Context, p string, w io.Writer) (int64, error) {
	return d.DownloadFrom(ctx, p, 0, w)
}

// DownloadFrom implements printer.TailReader.
func (d *Driver) DownloadFrom(ctx context.Context, p string, offset int64, w io.Writer) (int64, error) {
	host, err := d.storageHost()
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("http://%s:%d/server/files/gcodes/%s", host, defaultPort, escapePath(p)), nil)
	if err != nil {
		return 0, err
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	// no client timeout: files can be large; ctx bounds the transfer
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("download %s: %s", p, resp.Status)
	}
	return io.Copy(w, resp.Body)
}

func escapePath(p string) string {
	segs := strings.Split(strings.TrimPrefix(path.Clean("/"+p), "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// DeleteFiles implements printer.Storage.
func (d *Driver) DeleteFiles(ctx context.Context, paths []string) (int, error) {
	host, err := d.storageHost()
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, p := range paths {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
			fmt.Sprintf("http://%s:%d/server/files/gcodes/%s", host, defaultPort, escapePath(p)), nil)
		if err != nil {
			return n, err
		}
		resp, err := d.http.Do(req)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			errs = append(errs, fmt.Errorf("%s: %s", p, resp.Status))
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}
