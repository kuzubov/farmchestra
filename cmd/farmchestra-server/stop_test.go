package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A stop whose background work does not end (2026-12-15: the server hung
// after "shutting down" and had to be killed) goes on after the limit and
// writes the goroutine stacks to the logs folder.
func TestWaitStopped(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	if !waitStopped(log, dir, time.Second, func() {}) {
		t.Fatal("work that ended counted as stuck")
	}
	block := make(chan struct{})
	defer close(block)
	start := time.Now()
	if waitStopped(log, dir, 50*time.Millisecond, func() { <-block }) {
		t.Fatal("stuck work counted as ended")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the stop waited past its limit")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "stop-stuck-*.txt"))
	if len(files) != 1 {
		t.Fatalf("stack files: %v", files)
	}
	b, _ := os.ReadFile(files[0])
	if !strings.Contains(string(b), "TestWaitStopped") {
		t.Error("the stacks do not show the stuck goroutine")
	}
}
