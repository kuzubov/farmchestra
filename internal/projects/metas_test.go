package projects

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// What was read from the print files is kept, and read again when a file changes.
func TestReadMetasKept(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.gcode")
	write := func(s string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
	}
	read := func() float64 {
		outs := []Output{{Name: "a.gcode", Plate: 1}}
		readMetas(dir, outs)
		if outs[0].Path != file {
			t.Errorf("path %q", outs[0].Path)
		}
		return outs[0].Meta.WeightG
	}
	at := time.Now().Add(-time.Hour)
	write("; total filament used [g] = 10.00\n", at)
	first := read()
	if first == 0 {
		t.Fatal("no weight read")
	}
	// Same size and time: the kept answer is given, the file is not read.
	write("; total filament used [g] = 20.00\n", at)
	if g := read(); g != first {
		t.Errorf("read again without a change: %v", g)
	}
	write("; total filament used [g] = 20.00\n", at.Add(time.Minute))
	if g := read(); g != 2*first {
		t.Errorf("after a change: %v", g)
	}
	if err := os.WriteFile(filepath.Join(dir, metasFile), []byte("{half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if g := read(); g != 2*first {
		t.Errorf("with a broken file: %v", g)
	}
}
