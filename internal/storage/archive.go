package storage

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// Archived is the outcome for one file of an archive run.
type Archived struct {
	Source  string `json:"source"`          // path on the printer
	Local   string `json:"local"`           // local file, empty when the download failed
	Size    int64  `json:"size"`            // bytes downloaded
	Kind    string `json:"kind"`            // storage category
	Deleted bool   `json:"deleted"`         // removed from the printer
	Error   string `json:"error,omitempty"` // download or delete problem
}

// Tree lists all files below dir on a printer.
func (m *Manager) Tree(ctx context.Context, id, dir string) ([]printer.FileEntry, error) {
	s, err := m.store(id)
	if err != nil {
		return nil, err
	}
	if err := m.lock(ctx, id, true); err != nil {
		return nil, err
	}
	defer m.unlock(id)
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	return s.Tree(ctx, dir)
}

// ReadTail returns the last n bytes of a file on a printer, or the whole file
// when the printer cannot send a part (or the file is not longer).
func (m *Manager) ReadTail(ctx context.Context, id string, f printer.FileEntry, n int64) ([]byte, error) {
	s, err := m.store(id)
	if err != nil {
		return nil, err
	}
	if err := m.lock(ctx, id, true); err != nil {
		return nil, err
	}
	defer m.unlock(id)
	var b bytes.Buffer
	if r, ok := s.(printer.TailReader); ok && f.Size > n {
		tctx, cancel := context.WithTimeout(ctx, time.Minute)
		_, err := r.DownloadFrom(tctx, f.Path, f.Size-n, &b)
		cancel()
		// More than asked for: the printer does not know offsets and sent all.
		if got := int64(b.Len()); got == n || got == f.Size {
			return b.Bytes(), nil
		}
		m.log.Info("storage: a part of a file could not be read, reading all of it", "printer", id, "file", f.Name, "got", b.Len(), "err", err)
		b.Reset()
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if _, err := s.Download(dctx, f.Path, &b); int64(b.Len()) != f.Size {
		return nil, fmt.Errorf("download incomplete (%d of %d bytes): %v", b.Len(), f.Size, err)
	}
	return b.Bytes(), nil
}

// Archive downloads files into destDir and deletes each one from the printer only
// after its download is complete. Protected files are skipped. The progress is
// published as the printer's storage task. onFile is called after every file.
func (m *Manager) Archive(ctx context.Context, id string, files []printer.FileEntry, destDir, title string,
	onFile func(Archived)) ([]Archived, error) {
	s, err := m.store(id)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, err
	}
	task := &printer.StorageTask{Kind: "archive", Title: title, Total: len(files), StartedAt: time.Now()}
	for _, f := range files {
		task.TotalBytes += f.Size
	}
	m.status.SetStorageTask(id, task)

	var out []Archived
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			task.Error = err.Error()
			break
		}
		t := *task
		t.Current = f.Path
		m.status.SetStorageTask(id, &t)

		a := m.archiveOne(ctx, s, id, f, destDir)
		out = append(out, a)
		if onFile != nil {
			onFile(a)
		}
		task.Done = i + 1
		task.Bytes += a.Size
		if a.Error != "" {
			task.Failed++
		}
	}
	task.FinishedAt = time.Now()
	task.Current = ""
	m.status.SetStorageTask(id, task)
	go func() {
		if _, err := m.Scan(context.Background(), id); err != nil {
			m.log.Warn("storage rescan after archive failed", "printer", id, "err", err)
		}
	}()
	m.log.Info("storage archive done", "printer", id, "files", task.Done, "failed", task.Failed, "mb", task.Bytes>>20)
	return out, nil
}

func (m *Manager) archiveOne(ctx context.Context, s printer.Storage, id string, f printer.FileEntry, destDir string) Archived {
	cat, protected := printer.Classify(f.Path, false)
	a := Archived{Source: f.Path, Kind: cat}
	if protected || f.Dir {
		a.Error = "skipped: protected or folder"
		return a
	}
	local := uniquePath(filepath.Join(destDir, safeName(path.Base(f.Path))))
	tmp := local + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		a.Error = err.Error()
		return a
	}
	if err := m.lock(ctx, id, true); err != nil {
		out.Close()
		os.Remove(tmp)
		a.Error = err.Error()
		return a
	}
	dctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	start := time.Now()
	n, derr := s.Download(dctx, f.Path, out)
	took := time.Since(start)
	cancel()
	m.unlock(id)
	if n >= 4<<20 && took > time.Second { // only files big enough for a meaningful speed
		bps := int64(float64(n) / took.Seconds())
		m.status.SetTransferRate(id, bps)
		if m.OnRate != nil {
			m.OnRate(id, bps)
		}
	}
	cerr := out.Close()
	a.Size = n
	// Complete when at least the listed size arrived (a file still being written may
	// have grown). A transfer error after all bytes arrived is a known quirk of the
	// Bambu FTP servers (TLS close of the data channel) and is ignored.
	if cerr != nil || n < f.Size {
		os.Remove(tmp)
		a.Error = fmt.Sprintf("download incomplete (%d of %d bytes): %v", n, f.Size, firstErr(derr, cerr))
		return a
	}
	if err := os.Rename(tmp, local); err != nil {
		os.Remove(tmp)
		a.Error = err.Error()
		return a
	}
	a.Local = local

	if err := m.lock(ctx, id, true); err != nil {
		a.Error = "downloaded, not deleted: " + err.Error()
		return a
	}
	dctx, cancel = context.WithTimeout(ctx, time.Minute)
	_, err = s.DeleteFiles(dctx, []string{f.Path})
	cancel()
	m.unlock(id)
	if err != nil {
		a.Error = "downloaded, not deleted: " + err.Error()
		return a
	}
	a.Deleted = true
	return a
}

// StartArchive runs Archive in the background (one task per printer at a time).
func (m *Manager) StartArchive(id string, paths []string, destDir, title string, onFile func(Archived)) error {
	if _, err := m.store(id); err != nil {
		return err
	}
	m.mu.Lock()
	if m.tasks[id] {
		m.mu.Unlock()
		return ErrBusy
	}
	m.tasks[id] = true
	m.mu.Unlock()

	done := power.Begin("moving files from printer " + id + " to the server")
	go func() {
		defer done()
		defer func() {
			m.mu.Lock()
			delete(m.tasks, id)
			m.mu.Unlock()
		}()
		ctx := context.Background()
		// Sizes are needed to verify the downloads: look them up in their folders.
		want := map[string]bool{}
		dirs := map[string]bool{}
		for _, p := range paths {
			p = path.Clean("/" + p)
			want[p] = true
			dirs[path.Dir(p)] = true
		}
		var files []printer.FileEntry
		for dir := range dirs {
			list, err := m.List(ctx, id, dir)
			if err != nil {
				m.log.Warn("archive: list failed", "printer", id, "dir", dir, "err", err)
				continue
			}
			for _, f := range list {
				if want[f.Path] && !f.Dir {
					files = append(files, f)
				}
			}
		}
		if _, err := m.Archive(ctx, id, files, destDir, title, onFile); err != nil {
			m.log.Warn("archive failed", "printer", id, "err", err)
		}
	}()
	return nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// safeName keeps file names portable (ASCII letters, digits, dot, dash, underscore).
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		out = "file"
	}
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

// SafeName is exported for folder names built by other packages.
func SafeName(s string) string { return safeName(s) }

func uniquePath(p string) string {
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s_%d%s", base, i, ext)
		if _, err := os.Stat(c); os.IsNotExist(err) {
			return c
		}
	}
}
