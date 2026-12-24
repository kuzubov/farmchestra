package projects

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/slicer"
)

// TestCopiesLocalFile finds how many copies of a real project fit on its
// plate and slices the full plate:
// FARM_COPIES="in.3mf;out-folder;bambu or orca"
func TestCopiesLocalFile(t *testing.T) {
	v := os.Getenv("FARM_COPIES")
	if v == "" {
		t.Skip("FARM_COPIES not set")
	}
	a := strings.SplitN(v, ";", 3)
	if err := os.MkdirAll(a[1], 0o755); err != nil {
		t.Fatal(err)
	}
	m := &Manager{slicing: &slicing{paths: slicer.Detect(slicer.Paths{})}}
	fixed, laid := filepath.Join(a[1], "in.3mf"), filepath.Join(a[1], "laid.3mf")
	if err := Prepare(a[0], fixed, Changes{Place: true}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n, err := mostCopies(maxLayoutCopies, func(n int) (bool, int, error) {
		ok, first, err := m.arrangeCopies(ctx, a[2], fixed, laid, n, nil)
		t.Logf("%d copies: fits %v, first plate %d, %v", n, ok, first, err)
		return ok, first, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if n == 1 {
		t.Log("one copy only")
		return
	}
	if ok, _, err := m.arrangeCopies(ctx, a[2], fixed, laid, n, nil); err != nil || !ok {
		t.Fatalf("again: %v %v", ok, err)
	}
	res, err := slicer.Slice(ctx, m.slicing.paths, a[2], laid, filepath.Join(a[1], "sliced"), "out", true)
	if err != nil {
		t.Fatalf("slice: %v\n%s", err, res.Log)
	}
	meta, _ := Read(res.Outputs[0].Path)
	for _, p := range meta.Plates {
		t.Logf("max %d: plate %d, %d objects, %d min, %.1f g, footprint %+v", n, p.Index, len(p.Objects), p.TimeS/60, p.WeightG, p.Footprint)
	}
}
