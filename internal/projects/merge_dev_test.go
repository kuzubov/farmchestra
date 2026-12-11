package projects

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/slicer"
)

// TestMergeLocalFile merges every filament of a real project into filament 1,
// switches it to a printer model (empty: keeps the project's), slices it and
// counts the filament changes left in the G-code:
// FARM_MERGE="in.3mf;work-folder;Bambu Lab H2S;presets-folder".
func TestMergeLocalFile(t *testing.T) {
	v := os.Getenv("FARM_MERGE")
	if v == "" {
		t.Skip("FARM_MERGE not set")
	}
	var a [4]string
	copy(a[:], splitList(v))
	m, _ := Read(a[0])
	if !m.Sliced && len(m.Filaments) == 0 {
		t.Fatalf("%s: no filaments read", a[0])
	}
	merge := map[int]int{}
	for i := 2; i <= len(m.Filaments); i++ {
		merge[i] = 1
	}
	ch := Changes{Merge: merge}
	kind := "bambu"
	if a[2] != "" && !SameModel(a[2], m.PrinterModel) {
		st, err := presets.Open(a[3])
		if err != nil {
			t.Fatal(err)
		}
		sw := PlanSwitch(m, a[2], st)
		if !sw.OK() {
			t.Fatalf("switch: %s", sw.Text)
		}
		ch.Switch = &sw
		if !wantsSliced3MF(a[2]) {
			kind = "orca"
		}
	}
	if err := os.MkdirAll(a[1], 0o755); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(a[1], "merged.3mf")
	if err := Prepare(a[0], in, ch); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(a[1], "out")
	paths := slicer.Detect(slicer.Paths{})
	target := a[2]
	if target == "" {
		target = m.PrinterModel
	}
	res, err := slicer.Slice(context.Background(), paths, kind, in, out, "merged", wantsSliced3MF(target))
	if err != nil {
		t.Fatalf("slice: %v\n%s", err, res.Log)
	}
	change := regexp.MustCompile(`(?m)^(M620 S\d+A|T\d+\s*$)`)
	for _, o := range res.Outputs {
		gs, err := plateGcodes(o.Path)
		if err != nil {
			t.Fatal(err)
		}
		for name, g := range gs {
			t.Logf("%s %s: %d change lines, prime tower: %v", filepath.Base(o.Path), name,
				len(change.FindAll(g, -1)), regexp.MustCompile(`(?i); ?(FEATURE|TYPE): ?Prime tower`).Match(g))
		}
	}
}

// plateGcodes reads the G-code of every plate of a print file.
func plateGcodes(path string) (map[string][]byte, error) {
	if !strings.HasSuffix(path, ".3mf") {
		b, err := os.ReadFile(path)
		return map[string][]byte{"gcode": b}, err
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	out := map[string][]byte{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, ".gcode") {
			b, err := readZipFile(f)
			if err != nil {
				return nil, err
			}
			out[f.Name] = b
		}
	}
	return out, nil
}
