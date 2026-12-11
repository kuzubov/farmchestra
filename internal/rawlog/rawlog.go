// Package rawlog keeps the raw messages of the printers, one file a day per
// printer (<dir>/<id>_<yyyy-mm-dd>.jsonl), for Keep days.
package rawlog

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Keep is how long raw messages are kept.
const Keep = 7 * 24 * time.Hour

// Writer appends lines to the file of the day.
type Writer struct {
	dir, id string
	mu      sync.Mutex
	day     string
	f       *os.File
}

// Open makes the writer of a printer; nil when dir is "" (no raw log).
func Open(dir, id string) (*Writer, error) {
	if dir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Writer{dir: dir, id: id}, nil
}

// Write appends one line (a newline is added).
func (w *Writer) Write(line []byte) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	day := time.Now().Format("2006-01-02")
	if w.f == nil || day != w.day {
		if w.f != nil {
			w.f.Close()
			w.f = nil
		}
		f, err := os.OpenFile(filepath.Join(w.dir, w.id+"_"+day+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		w.f, w.day = f, day
	}
	_, _ = w.f.Write(append(line, '\n'))
}

// Close closes the file.
func (w *Writer) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
}

// Prune deletes the raw files not written for longer than keep (also the
// single files of older versions). It returns how many were deleted.
func Prune(dir string, keep time.Duration) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) <= keep {
			continue
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil {
			n++
		}
	}
	return n
}
