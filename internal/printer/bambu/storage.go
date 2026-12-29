package bambu

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"time"

	"github.com/jlaffaye/ftp"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Bambu printers expose their storage (microSD card or USB drive) over FTPS with
// implicit TLS on port 990, user "bblp", password = access code. The firmware
// FTP servers do not report free space, so only used space can be measured.

const ftpPort = 990

// ftp sessions are short; one at a time per printer (the printers allow few).
func (d *Driver) ftpDial(ctx context.Context) (*ftp.ServerConn, error) {
	d.ftpMu.Lock()
	host := d.getHost()
	conf := &tls.Config{
		InsecureSkipVerify: true, // self-signed printer certificate
		// vsftpd on the H2 series requires the data connections to resume the TLS
		// session of the control connection. Go keys its session cache by ServerName,
		// or by host:port when it is empty - and the data port differs - so a fixed
		// ServerName makes the data connections find the session.
		ServerName:         host,
		ClientSessionCache: tls.NewLRUClientSessionCache(4),
		MaxVersion:         tls.VersionTLS12,
	}
	c, err := ftp.Dial(fmt.Sprintf("%s:%d", host, ftpPort),
		ftp.DialWithContext(ctx),
		ftp.DialWithTimeout(15*time.Second),
		ftp.DialWithTLS(conf),
		ftp.DialWithDisabledEPSV(true),
	)
	if err != nil {
		d.ftpMu.Unlock()
		return nil, fmt.Errorf("storage connect: %w", err)
	}
	if err := c.Login("bblp", d.cfg.AccessCode); err != nil {
		_ = c.Quit()
		d.ftpMu.Unlock()
		return nil, fmt.Errorf("storage login: %w", err)
	}
	return c, nil
}

func (d *Driver) ftpClose(c *ftp.ServerConn) {
	_ = c.Quit()
	d.ftpMu.Unlock()
}

func entryFrom(dir string, e *ftp.Entry) printer.FileEntry {
	p := path.Join(dir, e.Name)
	isDir := e.Type == ftp.EntryTypeFolder
	cat, prot := printer.Classify(p, isDir)
	return printer.FileEntry{Path: p, Name: e.Name, Dir: isDir, Size: int64(e.Size), Modified: e.Time,
		Category: cat, Protected: prot}
}

func listDir(c *ftp.ServerConn, dir string) ([]printer.FileEntry, error) {
	entries, err := c.List(dir)
	if err != nil {
		return nil, err
	}
	out := []printer.FileEntry{}
	for _, e := range entries {
		if e.Name == "." || e.Name == ".." {
			continue
		}
		out = append(out, entryFrom(dir, e))
	}
	return out, nil
}

// walk lists dir recursively and returns all files; folder sizes are filled in.
func walk(ctx context.Context, c *ftp.ServerConn, dir string, depth int) ([]printer.FileEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if depth > 8 {
		return nil, nil
	}
	list, err := listDir(c, dir)
	if err != nil {
		return nil, err
	}
	var all []printer.FileEntry
	for _, e := range list {
		if e.Dir {
			sub, err := walk(ctx, c, e.Path, depth+1)
			if err != nil {
				return nil, err
			}
			all = append(all, sub...)
		} else {
			all = append(all, e)
		}
	}
	return all, nil
}

// ListFiles implements printer.Storage. Folder sizes are the totals of their content.
func (d *Driver) ListFiles(ctx context.Context, dir string) ([]printer.FileEntry, error) {
	dir = path.Clean("/" + dir)
	c, err := d.ftpDial(ctx)
	if err != nil {
		return nil, err
	}
	defer d.ftpClose(c)
	list, err := listDir(c, dir)
	if err != nil {
		return nil, err
	}
	for i, e := range list {
		if !e.Dir {
			continue
		}
		files, err := walk(ctx, c, e.Path, 1)
		if err != nil {
			return nil, err
		}
		var sum int64
		for _, f := range files {
			sum += f.Size
		}
		list[i].Size = sum
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Dir != list[j].Dir {
			return list[i].Dir
		}
		return list[i].Modified.After(list[j].Modified)
	})
	return list, nil
}

// ScanStorage implements printer.Storage.
func (d *Driver) ScanStorage(ctx context.Context) (printer.StorageUsage, error) {
	c, err := d.ftpDial(ctx)
	if err != nil {
		return printer.StorageUsage{}, err
	}
	defer d.ftpClose(c)
	files, err := walk(ctx, c, "/", 0)
	if err != nil {
		return printer.StorageUsage{}, err
	}
	u := printer.StorageUsage{Total: -1, Free: -1, Files: len(files), Categories: printer.SumCategories(files), ScannedAt: time.Now()}
	for _, f := range files {
		u.Used += f.Size
	}
	return u, nil
}

// Tree implements printer.Storage.
func (d *Driver) Tree(ctx context.Context, dir string) ([]printer.FileEntry, error) {
	c, err := d.ftpDial(ctx)
	if err != nil {
		return nil, err
	}
	defer d.ftpClose(c)
	dir = path.Clean("/" + dir)
	files, err := walk(ctx, c, dir, 0)
	if err != nil && dir != "/" {
		// a missing folder is simply empty
		if entries, lerr := c.List(path.Dir(dir)); lerr == nil {
			for _, e := range entries {
				if e.Name == path.Base(dir) {
					return nil, err
				}
			}
			return []printer.FileEntry{}, nil
		}
	}
	return files, err
}

// Download implements printer.Storage.
func (d *Driver) Download(ctx context.Context, p string, w io.Writer) (int64, error) {
	return d.DownloadFrom(ctx, p, 0, w)
}

// DownloadFrom implements printer.TailReader.
func (d *Driver) DownloadFrom(ctx context.Context, p string, offset int64, w io.Writer) (int64, error) {
	c, err := d.ftpDial(ctx)
	if err != nil {
		return 0, err
	}
	defer d.ftpClose(c)
	r, err := c.RetrFrom(path.Clean("/"+p), uint64(max(offset, 0)))
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, &ctxReader{ctx: ctx, r: r})
	// Bambu FTP servers sometimes stall on the TLS close of the data channel;
	// the size check by the caller decides whether the copy is complete.
	_ = r.Close()
	return n, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// DeleteFiles implements printer.Storage.
func (d *Driver) DeleteFiles(ctx context.Context, paths []string) (int, error) {
	c, err := d.ftpDial(ctx)
	if err != nil {
		return 0, err
	}
	defer d.ftpClose(c)
	n := 0
	var errs []error
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if err := c.Delete(path.Clean("/" + p)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}
