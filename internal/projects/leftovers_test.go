package projects

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/kuzubov/farmchestra/internal/groups"
)

func TestCleanWork(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) string {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var gone, kept []string
	for _, kind := range workDirs {
		gone = append(gone, write("a_P0001/.farm/"+kind+"/1_2/plate.gcode.3mf"))
	}
	gone = append(gone, write("a_P0001/.farm/upload/up-123"))
	for _, rel := range []string{"a_P0001/.farm/cache/1/outputs.json", "a_P0001/.farm/thumbs/1.png",
		"a_P0001/slicer/a.3mf", "a_P0001/slicer/send/a.3mf", "a_P0001/send/a.stl"} {
		kept = append(kept, write(rel))
	}
	New(slog.New(slog.NewTextHandler(io.Discard, nil)), root, nil, groups.Source{}).CleanWork()
	for _, p := range gone {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("still there: %s", p)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("removed: %s", p)
		}
	}
}
