// Package datadir describes the farm's data folder - one root folder with the
// database and everything else in sub-folders - and moves it to another place.
//
//	<root>/farm.db      SQLite database
//	<root>/projects/    print projects (source models, sliced files)
//	<root>/media/       videos and timelapses collected from the printers
//	<root>/backups/     database (and later file) backups
//	<root>/logs/        server log
//	<root>/raw/         raw printer messages (debug)
package datadir

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Layout holds the absolute paths of the data folder and its parts.
type Layout struct {
	Root     string `json:"root"`
	DB       string `json:"db"`
	Projects string `json:"projects"`
	Media    string `json:"media"`
	Backups  string `json:"backups"`
	Logs     string `json:"logs"`
	Raw      string `json:"raw"`
}

// DBFile is the database file name inside the root.
const DBFile = "farm.db"

// New returns the layout of the data folder at root (made absolute).
func New(root string) (Layout, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return Layout{}, err
	}
	return Layout{
		Root:     abs,
		DB:       filepath.Join(abs, DBFile),
		Projects: filepath.Join(abs, "projects"),
		Media:    filepath.Join(abs, "media"),
		Backups:  filepath.Join(abs, "backups"),
		Logs:     filepath.Join(abs, "logs"),
		Raw:      filepath.Join(abs, "raw"),
	}, nil
}

// Ensure creates the root and all sub-folders.
func (l Layout) Ensure() error {
	for _, d := range []string{l.Root, l.Projects, l.Media, l.Backups, l.Logs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// Part is one entry of the usage report.
type Part struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
}

// Usage reports the size of the database and of each sub-folder.
func (l Layout) Usage() []Part {
	parts := []Part{{Name: "database", Path: l.DB}}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(l.DB + suffix); err == nil {
			parts[0].Bytes += fi.Size()
			if suffix == "" {
				parts[0].Files = 1
			}
		}
	}
	for _, p := range []Part{{Name: "projects", Path: l.Projects}, {Name: "media", Path: l.Media},
		{Name: "backups", Path: l.Backups}, {Name: "logs", Path: l.Logs}, {Name: "raw", Path: l.Raw}} {
		p.Bytes, p.Files = dirSize(p.Path)
		parts = append(parts, p)
	}
	return parts
}

func dirSize(dir string) (int64, int) {
	var size int64
	var n int
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			size += fi.Size()
			n++
		}
		return nil
	})
	return size, n
}

// CheckTarget validates a new place for the data folder: an absolute path that
// is neither inside the current root nor contains it, and that does not exist
// yet or is an empty folder.
func CheckTarget(current, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("the new folder is empty")
	}
	if !filepath.IsAbs(target) {
		return "", fmt.Errorf("give a full path, for example D:\\FarmData (got %q)", target)
	}
	target = filepath.Clean(target)
	cur := filepath.Clean(current)
	if samePath(cur, target) {
		return "", errors.New("this is the current folder")
	}
	if within(cur, target) {
		return "", errors.New("the new folder is inside the current one")
	}
	if within(target, cur) {
		return "", errors.New("the current folder is inside the new one")
	}
	fi, err := os.Stat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		parent := filepath.Dir(target)
		if _, err := os.Stat(parent); err != nil {
			return "", fmt.Errorf("%s does not exist", parent)
		}
		return target, nil
	case err != nil:
		return "", err
	case !fi.IsDir():
		return "", fmt.Errorf("%s is a file, not a folder", target)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", err
	}
	if len(entries) > 0 {
		return "", fmt.Errorf("%s is not empty: pick a new or an empty folder", target)
	}
	return target, nil
}

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

// within reports whether path lies inside dir (not equal to it).
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// MoveResult describes a finished (or failed) move.
type MoveResult struct {
	From  string `json:"from"`
	To    string `json:"to"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
	// LeftBehind lists files that were copied but could not be removed from the
	// old place (for example held open by another program).
	LeftBehind []string `json:"left_behind,omitempty"`
}

// Move moves everything inside from into to. Each top-level entry is renamed
// when both folders are on the same disk, otherwise copied and then removed.
// When a step fails, the entries already moved are put back, so the data stays
// complete in the old place. The database must be closed before the call.
func Move(from, to string) MoveResult {
	res := MoveResult{From: from, To: to}
	res.Bytes, res.Files = dirSize(from)
	if err := os.MkdirAll(to, 0o755); err != nil {
		res.Error = err.Error()
		return res
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	type done struct {
		name   string
		copied bool // copied, the source is still in place
	}
	var moved []done
	rollback := func() {
		for i := len(moved) - 1; i >= 0; i-- {
			dst := filepath.Join(to, moved[i].name)
			if moved[i].copied {
				_ = os.RemoveAll(dst)
			} else {
				_ = os.Rename(dst, filepath.Join(from, moved[i].name))
			}
		}
	}
	for _, e := range entries {
		src, dst := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		if err := os.Rename(src, dst); err == nil {
			moved = append(moved, done{name: e.Name()})
			continue
		}
		// Another disk, or a file held open: copy it instead.
		if err := copyTree(src, dst); err != nil {
			_ = os.RemoveAll(dst)
			rollback()
			res.Error = fmt.Sprintf("copy %s: %v", e.Name(), err)
			return res
		}
		moved = append(moved, done{name: e.Name(), copied: true})
	}
	// Everything is in the new place: remove the copied originals.
	for _, m := range moved {
		if !m.copied {
			continue
		}
		res.LeftBehind = append(res.LeftBehind, removeTree(filepath.Join(from, m.name))...)
	}
	if left, _ := os.ReadDir(from); len(left) == 0 {
		_ = os.Remove(from)
	}
	res.OK = true
	return res
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != fi.Size() {
		err = fmt.Errorf("copied %d of %d bytes", n, fi.Size())
	}
	if err == nil {
		_ = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	}
	return err
}

// removeTree removes a file or folder and returns what could not be removed.
func removeTree(p string) []string {
	if err := os.RemoveAll(p); err == nil {
		return nil
	}
	var left []string
	_ = filepath.WalkDir(p, func(f string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			left = append(left, f)
		}
		return nil
	})
	if len(left) == 0 {
		left = []string{p}
	}
	return left
}

// existingParent returns path or its nearest existing parent folder.
func existingParent(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}
