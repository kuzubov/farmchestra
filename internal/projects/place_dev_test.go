package projects

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/slicer"
)

// TestPlaceLocalFile slices a real project on its own two-nozzle model the way
// a print does, with Bambu Studio:
// FARM_PLACE="in.3mf;out-folder;nozzles" where nozzles is the printer extruder
// of each filament ("0,0" = both on extruder 0, "0,1" = one each) or "" for
// the background slicing (no slots chosen).
func TestPlaceLocalFile(t *testing.T) {
	v := os.Getenv("FARM_PLACE")
	if v == "" {
		t.Skip("FARM_PLACE not set")
	}
	a := strings.SplitN(v, ";", 3)
	for len(a) < 3 {
		a = append(a, "")
	}
	ch := Changes{Place: true}
	if a[2] != "" {
		ch.Nozzles = map[int]int{}
		for i, s := range strings.Split(a[2], ",") {
			n, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil {
				t.Fatal(err)
			}
			ch.Nozzles[i+1] = n
		}
	}
	if err := os.MkdirAll(a[1], 0o755); err != nil {
		t.Fatal(err)
	}
	fixed := filepath.Join(a[1], "in.3mf")
	if err := Prepare(a[0], fixed, ch); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	m, _ := Read(fixed)
	for _, p := range m.Plates {
		t.Logf("plate %d box %+v maps %v", p.Index, p.Box, p.FilamentMaps)
	}
	res, err := slicer.Slice(context.Background(), slicer.Detect(slicer.Paths{}), "bambu", fixed, a[1], "out", true)
	if err != nil {
		t.Fatalf("slice: %v\n%s", err, res.Log)
	}
	for _, o := range res.Outputs {
		t.Logf("sliced %s", o.Path)
	}
}
