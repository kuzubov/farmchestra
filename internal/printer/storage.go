package printer

import (
	"context"
	"io"
	"path"
	"strings"
	"time"
)

// FileEntry is a file or folder on the printer's storage.
type FileEntry struct {
	Path     string    `json:"path"` // absolute within the storage, "/" separated
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"` // bytes; for folders the total of their content when known
	Modified time.Time `json:"modified"`
	Category string    `json:"category"`
	// Protected entries belong to the printer itself and cannot be deleted from the farm.
	Protected bool `json:"protected,omitempty"`
}

// CategoryUsage is how much space one kind of content takes.
type CategoryUsage struct {
	ID    string `json:"id"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
}

// StorageUsage is the result of a storage scan.
type StorageUsage struct {
	Total      int64           `json:"total"` // bytes, -1 when the printer does not report it
	Used       int64           `json:"used"`  // bytes used (by the scanned files when Total is unknown)
	Free       int64           `json:"free"`  // bytes, -1 when unknown
	Files      int             `json:"files"`
	Categories []CategoryUsage `json:"categories"`
	ScannedAt  time.Time       `json:"scanned_at"`
	Error      string          `json:"error,omitempty"` // last scan error; the numbers are from the last good scan
}

// StorageTask is a long storage operation (e.g. download and delete of many files).
type StorageTask struct {
	Kind       string    `json:"kind"` // archive
	Title      string    `json:"title"`
	Total      int       `json:"total"` // files
	Done       int       `json:"done"`
	Failed     int       `json:"failed"`
	Bytes      int64     `json:"bytes"` // downloaded so far
	TotalBytes int64     `json:"total_bytes"`
	Current    string    `json:"current,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// Storage is implemented by drivers that can browse and clean the printer's storage.
type Storage interface {
	// ListFiles lists one folder ("/" = root).
	ListFiles(ctx context.Context, dir string) ([]FileEntry, error)
	// ScanStorage walks the whole storage and sums it up.
	ScanStorage(ctx context.Context) (StorageUsage, error)
	// DeleteFiles removes files (not folders). Returns how many were deleted.
	DeleteFiles(ctx context.Context, paths []string) (int, error)
	// Tree lists all files below dir (recursive, files only). A missing dir is empty.
	Tree(ctx context.Context, dir string) ([]FileEntry, error)
	// Download copies one file to w and returns the number of bytes.
	Download(ctx context.Context, path string, w io.Writer) (int64, error)
}

// TailReader is storage that can send a file from a given byte to its end. A
// printer may send the whole file all the same: the caller goes by the number
// of bytes.
type TailReader interface {
	DownloadFrom(ctx context.Context, path string, offset int64, w io.Writer) (int64, error)
}

// Storage content categories.
const (
	CatPrints    = "prints"    // print files: .gcode, .3mf, laser projects .lac
	CatVideo     = "video"     // continuous camera recordings
	CatTimelapse = "timelapse" // timelapse videos
	CatSystem    = "system"    // logs, caches and other files of the printer itself
	CatOther     = "other"
)

// systemDirs are top-level folders owned by printer firmware.
var systemDirs = map[string]bool{
	"logger": true, "cache": true, "recorder": true, "image": true, ".thumbs": true, "thumbs": true,
}

// systemFiles are top-level files the firmware needs.
var systemFiles = map[string]bool{"verify_job": true}

// Classify assigns a category to a storage path and tells whether it is protected.
func Classify(p string, dir bool) (category string, protected bool) {
	p = path.Clean("/" + p)
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	top := strings.ToLower(parts[0])
	switch {
	case top == "ipcam" && len(parts) == 2 && strings.EqualFold(parts[1], "index"):
		return CatSystem, true // the recorder's bookkeeping file
	case top == "ipcam":
		return CatVideo, dir && len(parts) == 1
	case top == "timelapse":
		return CatTimelapse, dir && len(parts) == 1
	case systemDirs[top]:
		return CatSystem, true
	case len(parts) == 1 && systemFiles[top]:
		return CatSystem, true
	}
	for _, part := range parts {
		if strings.EqualFold(part, ".thumbs") {
			return CatSystem, true
		}
	}
	if dir {
		return CatOther, false
	}
	name := strings.ToLower(parts[len(parts)-1])
	if strings.HasSuffix(name, ".gcode") || strings.HasSuffix(name, ".3mf") || strings.HasSuffix(name, ".gco") || strings.HasSuffix(name, ".lac") {
		return CatPrints, false
	}
	return CatOther, false
}

// SumCategories totals files by category in a fixed order.
func SumCategories(files []FileEntry) []CategoryUsage {
	order := []string{CatPrints, CatVideo, CatTimelapse, CatSystem, CatOther}
	m := map[string]*CategoryUsage{}
	for _, id := range order {
		m[id] = &CategoryUsage{ID: id}
	}
	for _, f := range files {
		if f.Dir {
			continue
		}
		c := m[f.Category]
		if c == nil {
			c = m[CatOther]
		}
		c.Bytes += f.Size
		c.Files++
	}
	out := []CategoryUsage{}
	for _, id := range order {
		if m[id].Files > 0 {
			out = append(out, *m[id])
		}
	}
	return out
}
