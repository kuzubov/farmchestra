package projects

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/slicer"
)

// TestPartsLocalFile shows the things on a plate of a real project and slices
// some of them: FARM_PARTS = "project.3mf|plate|key,key|out folder|bambu or orca|3mf or gcode".
func TestPartsLocalFile(t *testing.T) {
	a := strings.Split(os.Getenv("FARM_PARTS"), "|")
	if len(a) != 6 {
		t.Skip("FARM_PARTS is not set")
	}
	plate, _ := strconv.Atoi(a[1])
	start := time.Now()
	pp, err := ReadPlateParts(a[0], plate)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read in %v, bed %v x %v", time.Since(start), pp.BedW, pp.BedH)
	for _, p := range pp.Parts {
		t.Logf("%-20s %-12s share %.3f, %d runs", p.Key, p.Label, p.Share, len(p.Rows)/3)
	}
	in := filepath.Join(a[3], "some.3mf")
	if err := keepParts(a[0], in, plate, strings.Split(a[2], ",")); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]string{"full": a[0], "some": in} {
		res, err := slicer.SlicePlate(context.Background(), slicer.Detect(slicer.Paths{}), a[4], f, filepath.Join(a[3], name), name, a[5] == "3mf", plate)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, res.Log)
		}
		for _, o := range res.Outputs {
			m, _ := Read(o.Path)
			t.Logf("%s: %s plate %d, plates %v, %d s, %.1f g", name, filepath.Base(o.Path), o.Plate, m.GcodePlates, m.TimeS, m.WeightG)
			for _, p := range m.Plates {
				t.Logf("   plate %d %q objects %v box %+v filaments %d", p.Index, p.Name, p.Objects, p.Footprint, len(p.Filaments))
			}
		}
	}
}
