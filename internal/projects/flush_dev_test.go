package projects

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/slicer"
)

// TestFlushMatchesBambuStudio works out the flushing volumes of real projects
// from their own colours and compares them with the matrix Bambu Studio wrote
// (a matrix the owner edited by hand differs, of course):
// FARM_FLUSH="flush-data-folder;project.3mf;project.3mf...".
func TestFlushMatchesBambuStudio(t *testing.T) {
	v := os.Getenv("FARM_FLUSH")
	if v == "" {
		t.Skip("FARM_FLUSH not set")
	}
	args := splitList(v)
	data := loadFlushData(args[0])
	for _, in := range args[1:] {
		zr, err := zip.OpenReader(in)
		if err != nil {
			t.Fatal(err)
		}
		var b []byte
		for _, f := range zr.File {
			if f.Name == "Metadata/project_settings.config" {
				b, _ = readZipFile(f)
			}
		}
		zr.Close()
		var c map[string]any
		if json.Unmarshal(b, &c) != nil {
			t.Errorf("%s: no settings", in)
			continue
		}
		cols := settingList(c, "filament_colour")
		matrix := settingList(c, "flush_volumes_matrix")
		ids := settingList(c, "filament_ids")
		n := len(cols)
		if n < 2 || len(matrix)%(n*n) != 0 {
			continue
		}
		same, all := 0, 0
		for e := range len(matrix) / (n * n) {
			set, mins, ok := nozzleFlush(c, e, n)
			if !ok {
				t.Errorf("%s: nozzle %d: no flush settings", filepath.Base(in), e)
				continue
			}
			for i := range n {
				for j := range n {
					if i == j {
						continue
					}
					a, _ := parseRGB(cols[i])
					d, _ := parseRGB(cols[j])
					fid, _ := listAt(ids, i)
					tid, _ := listAt(ids, j)
					got := data.flushVolume(a, d, fid, tid, mins[i], set)
					want, _ := strconv.ParseFloat(matrix[e*n*n+i*n+j], 64)
					all++
					if got == int(want) {
						same++
					} else {
						t.Logf("%s: nozzle %d %s->%s: farm %d, file %v", filepath.Base(in), e, cols[i], cols[j], got, want)
					}
				}
			}
		}
		t.Logf("%s: %d of %d volumes the same", filepath.Base(in), same, all)
	}
}

// TestRecolourLocalFile writes spool colours into a real project, slices it
// with Bambu Studio and logs the flush of every filament change:
// FARM_RECOLOUR="in.3mf;work-folder;1=000000;2=FFFFFF".
func TestRecolourLocalFile(t *testing.T) {
	v := os.Getenv("FARM_RECOLOUR")
	if v == "" {
		t.Skip("FARM_RECOLOUR not set")
	}
	a := splitList(v)
	colours := map[int]string{}
	for _, kv := range a[2:] {
		var n int
		var c string
		if _, err := fmt.Sscanf(strings.Replace(kv, "=", " ", 1), "%d %s", &n, &c); err != nil {
			t.Fatalf("%q: %v", kv, err)
		}
		colours[n] = c
	}
	paths := slicer.Detect(slicer.Paths{})
	ch := Changes{Colours: colours, FlushDir: filepath.Join(filepath.Dir(paths.BambuStudio), "resources", "flush")}
	if err := os.MkdirAll(a[1], 0o755); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(a[1], "recoloured.3mf")
	if err := Prepare(a[0], in, ch); err != nil {
		t.Fatal(err)
	}
	res, err := slicer.Slice(context.Background(), paths, "bambu", in, filepath.Join(a[1], "out"), "recoloured", true)
	if err != nil {
		t.Fatalf("slice: %v\n%s", err, res.Log)
	}
	flush := regexp.MustCompile(`(?m)^(M620 S\d+A|M620\.10 A1 .*)$`)
	for _, o := range res.Outputs {
		gs, err := plateGcodes(o.Path)
		if err != nil {
			t.Fatal(err)
		}
		for name, g := range gs {
			for _, l := range flush.FindAll(g, -1) {
				t.Logf("%s: %s", name, l)
			}
		}
	}
}
