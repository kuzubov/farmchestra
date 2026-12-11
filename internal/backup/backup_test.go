package backup

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func testManager(t *testing.T) (*Manager, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := New(slog.New(slog.NewTextHandler(io.Discard, nil)), st, filepath.Join(dir, "backups"))
	return m, st, m.dir
}

func TestBackupIsReadable(t *testing.T) {
	ctx := context.Background()
	m, st, dir := testManager(t)
	if err := st.UpsertPrinter(ctx, printer.Config{ID: "prn-1", Label: "7", Brand: "mock", Host: "h"}); err != nil {
		t.Fatal(err)
	}
	c, err := m.BackupNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := store.Open(filepath.Join(dir, c.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	label, _, err := cp.PrinterMeta(ctx, "prn-1")
	if err != nil || label != "7" {
		t.Fatalf("copy: label %q err %v", label, err)
	}
	if _, err := os.Stat(filepath.Join(dir, c.Name+".tmp")); !os.IsNotExist(err) {
		t.Errorf("temporary file left: %v", err)
	}
	st2, _ := m.Status(ctx)
	if st2.Last == nil || !st2.Last.OK || len(st2.Copies) != 1 {
		t.Errorf("status: %+v", st2)
	}
}

func TestRotateKeepsNewest(t *testing.T) {
	ctx := context.Background()
	m, _, dir := testManager(t)
	if _, err := m.SaveSettings(ctx, Settings{Enabled: true, Time: "3:00", Keep: 3}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := []string{"farm-20261101-030000.db", "farm-20261102-030000.db", "farm-20261103-030000.db",
		"farm-20261104-030000.db", "notes.txt", "farm.db"}
	for _, n := range old {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stale := filepath.Join(dir, "farm-20261101-040000.db.tmp")
	_ = os.WriteFile(stale, []byte("x"), 0o644)
	_ = os.Chtimes(stale, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour))

	c, err := m.BackupNow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{c.Name: true, "farm-20261104-030000.db": true, "farm-20261103-030000.db": true,
		"notes.txt": true, "farm.db": true}
	entries, _ := os.ReadDir(dir)
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Name()] = true
	}
	for n := range want {
		if !got[n] {
			t.Errorf("%s removed", n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("left: %v", got)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	m, _, _ := testManager(t)
	s, err := m.Settings(ctx)
	if err != nil || !s.Enabled || s.Time != DefaultTime || s.Keep != DefaultKeep {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	for _, bad := range []Settings{{Time: "24:00", Keep: 3}, {Time: "abc", Keep: 3}, {Time: "03:00", Keep: 0},
		{Time: "03:00", Keep: MaxKeep + 1}} {
		if _, err := m.SaveSettings(ctx, bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if _, err := m.SaveSettings(ctx, Settings{Enabled: false, Time: "4:5", Keep: 2}); err != nil {
		t.Fatal(err)
	}
	s, _ = m.Settings(ctx)
	if s.Enabled || s.Time != "04:05" || s.Keep != 2 {
		t.Errorf("stored: %+v", s)
	}
}

func TestNextRun(t *testing.T) {
	loc := time.Local
	now := time.Date(2026, 12, 2, 2, 0, 0, 0, loc)
	if got := NextRun(now, "03:00"); !got.Equal(time.Date(2026, 12, 2, 3, 0, 0, 0, loc)) {
		t.Errorf("before: %v", got)
	}
	if got := NextRun(now, "02:00"); !got.Equal(time.Date(2026, 12, 3, 2, 0, 0, 0, loc)) {
		t.Errorf("same minute: %v", got)
	}
	if got := NextRun(time.Date(2026, 12, 31, 23, 0, 0, 0, loc), "01:30"); !got.Equal(time.Date(2027, 1, 1, 1, 30, 0, 0, loc)) {
		t.Errorf("new year: %v", got)
	}
}
