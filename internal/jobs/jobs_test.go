package jobs

import (
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestMatchPrintFile(t *testing.T) {
	files := []printer.FileEntry{
		{Path: "/a.gcode.3mf", Name: "a.gcode.3mf", Category: printer.CatPrints},
		{Path: "/sub/b.gcode", Name: "b.gcode", Category: printer.CatPrints},
		{Path: "/ipcam/c.mp4", Name: "c.mp4", Category: printer.CatVideo},
	}
	cases := []struct{ file, name, want string }{
		{"/sub/b.gcode", "", "/sub/b.gcode"},                  // exact path (Moonraker)
		{"b.gcode", "", "/sub/b.gcode"},                       // base name
		{"/data/Metadata/plate_1.gcode", "a", "/a.gcode.3mf"}, // inside a 3mf: use job name
		{"", "A", "/a.gcode.3mf"},                             // job name, case-insensitive
		{"", "c", ""},                                         // videos are never print files
		{"", "missing", ""},
	}
	for _, c := range cases {
		got := matchPrintFile(files, c.file, c.name)
		path := ""
		if got != nil {
			path = got.Path
		}
		if path != c.want {
			t.Errorf("file=%q name=%q: got %q, want %q", c.file, c.name, path, c.want)
		}
	}
}

func TestJobFolder(t *testing.T) {
	j := &store.Job{ID: 7, Name: "Big part / v2", StartedAt: time.Date(2026, 12, 1, 15, 30, 0, 0, time.Local)}
	if got := JobFolder(j); got != "2026-12-01_1530_job7_Big_part___v2" {
		t.Errorf("folder = %q", got)
	}
}
