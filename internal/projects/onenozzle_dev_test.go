package projects

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/slicer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// TestOneNozzleLocalFile prepares a print of a real two-colour H2D project with
// Bambu Studio, next to a right background slicing, and wants the state of the
// colour check ("fixed" = OrcaSlicer took over) and, for a whole plate, the
// filaments of every layer as in the background slicing:
// FARM_ONE_NOZZLE="project.3mf;background.gcode.3mf;nozzles;state[;plate;key,key]"
// (nozzles as in FARM_PLACE, keys = the parts to print, see keepParts).
func TestOneNozzleLocalFile(t *testing.T) {
	l := splitList(os.Getenv("FARM_ONE_NOZZLE"))
	if len(l) < 4 {
		t.Skip("FARM_ONE_NOZZLE not set")
	}
	root := t.TempDir()
	b, err := os.ReadFile(l[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "p", "slicer"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(root, "p", "slicer", "a.3mf")
	if err := os.WriteFile(in, b, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(in)
	if err != nil {
		t.Fatal(err)
	}
	f := store.ProjectFile{ID: 1, Path: "slicer/a.3mf", ModTime: info.ModTime()}
	back := []Output{{Name: "b", Path: l[1]}}
	m := &Manager{root: root, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		slicing: &slicing{paths: slicer.Detect(slicer.Paths{}), state: map[sliceKey]*SliceState{
			{file: 1}: {State: "done", source: f.ModTime, outputs: back, Colours: &ColourCheck{State: "ok"}}},
			byModel: map[string]string{squash("Bambu Lab H2D"): "bambu"}}}
	ch := Changes{Place: true, Nozzles: map[int]int{}}
	for i, s := range strings.Split(l[2], ",") {
		if ch.Nozzles[i+1], err = strconv.Atoi(s); err != nil {
			t.Fatal(err)
		}
	}
	if len(l) == 6 {
		if ch.PartPlate, err = strconv.Atoi(l[4]); err != nil {
			t.Fatal(err)
		}
		ch.Parts = strings.Split(l[5], ",")
	}
	_, outs, _, check, err := m.slice(context.Background(), &store.Project{Folder: "p"}, f, "send", ch)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("check %+v", check)
	if check == nil || check.State != l[3] {
		t.Fatalf("want %s", l[3])
	}
	if len(ch.Parts) == 0 && !m.likeBackground(f, "", outs) {
		t.Fatal("the print file has other filaments than the background slicing")
	}
}
