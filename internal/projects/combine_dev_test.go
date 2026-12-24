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

// TestCombineLocalFiles puts real projects on one plate and slices it:
// FARM_COMBINE="out-folder;bambu or orca;a.3mf;b.3mf;..." (all filaments count as used)
func TestCombineLocalFiles(t *testing.T) {
	v := os.Getenv("FARM_COMBINE")
	if v == "" {
		t.Skip("FARM_COMBINE not set")
	}
	a := strings.Split(v, ";")
	if err := os.MkdirAll(a[0], 0o755); err != nil {
		t.Fatal(err)
	}
	var kinds []KindSource
	for i, f := range a[2:] {
		meta, _ := Read(f)
		k := KindSource{Name: filepath.Base(f), File: f, Each: i + 1}
		for n := range meta.Filaments {
			k.Used = append(k.Used, n+1)
		}
		kinds = append(kinds, k)
	}
	base := filepath.Join(a[0], "mix.3mf")
	mix, err := Combine(kinds, os.Getenv("FARM_FLUSH"), base)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", *mix)
	m := &Manager{slicing: &slicing{paths: slicer.Detect(slicer.Paths{})}}
	counts := onesOf(len(kinds))
	if c := os.Getenv("FARM_COUNTS"); c != "" { // "0,2,1"
		for i, n := range strings.Split(c, ",") {
			counts[i], _ = strconv.Atoi(n)
		}
	}
	ok, _, err := m.arrangeCopies(context.Background(), a[1], base, filepath.Join(a[0], "laid.3mf"), 1, counts)
	if err != nil || !ok {
		t.Fatalf("arrange: %v %v", ok, err)
	}
	lm, _ := Read(filepath.Join(a[0], "laid.3mf"))
	t.Logf("tower %+v, issues %+v, mix kept %v, objects %d, want %d", lm.Tower, TowerIssues(lm), lm.Mix != nil, len(lm.Plates[0].Objects), mix.Objects(counts))
	res, err := slicer.Slice(context.Background(), slicer.Detect(slicer.Paths{}), a[1], filepath.Join(a[0], "laid.3mf"),
		filepath.Join(a[0], "sliced"), "out", true)
	if err != nil {
		t.Fatalf("slice: %v\n%s", err, res.Log)
	}
	meta, _ := Read(res.Outputs[0].Path)
	// Every kind must weigh what it does alone (a mesh taken for another would not).
	sum := 0.0
	for i, f := range a[2:] {
		one, err := slicer.Slice(context.Background(), slicer.Detect(slicer.Paths{}), a[1], f, filepath.Join(a[0], "one"+string(rune('0'+i))), "one", true)
		if err != nil {
			t.Fatal(err)
		}
		om, _ := Read(one.Outputs[0].Path)
		t.Logf("%s alone: %.1f g", filepath.Base(f), om.WeightG)
		sum += om.WeightG
	}
	t.Logf("together %.1f g, alone %.1f g", meta.WeightG, sum)
	for _, p := range meta.Plates {
		t.Logf("plate %d: %q, %d min, %.1f g, %+v", p.Index, p.Objects, p.TimeS/60, p.WeightG, p.Filaments)
	}
}
