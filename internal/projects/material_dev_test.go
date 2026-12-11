package projects

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/slicer"
)

func zipJSON(t *testing.T, path, name string) map[string]any {
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name == name {
			r, _ := f.Open()
			b, _ := io.ReadAll(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			return m
		}
	}
	return nil
}

// FARM_MAT="in.3mf;model;type;brand;outdir"
func TestMaterialDev(t *testing.T) {
	v := os.Getenv("FARM_MAT")
	if v == "" {
		t.Skip()
	}
	a := strings.Split(v, ";")
	st, err := presets.Open("D:/FarmData/presets")
	if err != nil {
		t.Fatal(err)
	}
	m, _ := Read(a[0])
	var sw Switch
	if SameModel(m.PrinterModel, a[1]) {
		sw = PlanSwitch(m, m.PrinterModel, st)
		sw.keep = true
	} else {
		sw = PlanSwitch(m, a[1], st)
	}
	if !sw.OK() {
		t.Fatalf("switch %+v", sw)
	}
	p, ok := FilamentFor(st, sw.Machine, Loaded{Type: a[2], Brand: a[3]})
	if !ok {
		t.Fatal("no preset")
	}
	for n := 1; n <= len(sw.Filaments); n++ {
		if err := sw.SetMaterial(n, p); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("presets %v", sw.Filaments)
	_ = os.MkdirAll(a[4], 0o755)
	in := filepath.Join(a[4], "in.3mf")
	if err := Prepare(a[0], in, Changes{Switch: &sw}); err != nil {
		t.Fatal(err)
	}
	before := zipJSON(t, a[0], "Metadata/project_settings.config")
	after := zipJSON(t, in, "Metadata/project_settings.config")
	var diff []string
	for k, v := range after {
		if fmt.Sprint(before[k]) != fmt.Sprint(v) {
			diff = append(diff, k)
		}
	}
	t.Logf("%d settings changed; non-filament ones: %v", len(diff), func() []string {
		var o []string
		for _, k := range diff {
			if !strings.HasPrefix(k, "filament") && !strings.Contains(k, "temp") && !strings.Contains(k, "fan") {
				o = append(o, k)
			}
		}
		return o
	}())
	res, err := slicer.Slice(context.Background(), slicer.Detect(slicer.Paths{}), "orca", in, a[4], "out", wantsSliced3MF(a[1]))
	if err != nil {
		t.Fatalf("slice: %v %s", err, res.Log)
	}
	re := regexp.MustCompile(`(?m)^(M10[49] S[1-9]\d+|M190 S\d+|; filament_type = .*|; filament_settings_id = .*|; layer_height = .*|; sparse_infill_density = .*|; wall_loops = .*)`)
	for _, o := range res.Outputs {
		var text string
		if strings.HasSuffix(o.Path, ".3mf") {
			z, _ := zip.OpenReader(o.Path)
			for _, f := range z.File {
				if strings.HasSuffix(f.Name, ".gcode") {
					r, _ := f.Open()
					b, _ := io.ReadAll(r)
					text += string(b)
				}
			}
			z.Close()
		} else {
			b, _ := os.ReadFile(o.Path)
			text = string(b)
		}
		seen := map[string]bool{}
		for _, l := range re.FindAllString(text, -1) {
			if !seen[l] {
				seen[l] = true
				t.Logf("%s: %s", filepath.Base(o.Path), l)
			}
		}
	}
}
