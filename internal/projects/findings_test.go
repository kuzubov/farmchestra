package projects

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/slicer"
)

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in.3mf")
	w, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(w)
	for n, s := range files {
		f, _ := zw.Create(n)
		_, _ = io.WriteString(f, s)
	}
	if err := errors.Join(zw.Close(), w.Close()); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMoveTowers(t *testing.T) {
	b, err := moveTowers([]byte(`{"wipe_tower_x": ["10"], "wipe_tower_y": ["20"], "name": "a<b"}`), []towerMove{{plate: 2, x: 30, y: 45.5}}, 3)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		X    []string `json:"wipe_tower_x"`
		Y    []string `json:"wipe_tower_y"`
		Name string   `json:"name"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.X, " ") != "10 30 10" || strings.Join(c.Y, " ") != "20 45.5 20" || c.Name != "a<b" {
		t.Errorf("got %+v", c)
	}
}

func TestTowerFindings(t *testing.T) {
	over := towerFindings(towerMeta(chuck(153, 146, 100, 180), 165, 200), codeConflict)
	if len(over) != 1 || over[0].Fix != FixTower || over[0].Level != "error" {
		t.Fatalf("on the part: %+v", over)
	}
	out := towerFindings(towerMeta(chuck(169, 159, 60, 100), 330, 310), codeOutside)
	if len(out) != 1 || out[0].Fix != FixTower {
		t.Fatalf("over the edge: %+v", out)
	}
	// Sliced all the same: only a tower clearly over the edge is said.
	if l := towerFindings(towerMeta(chuck(169, 159, 60, 100), 330, 310), 0); len(l) != 1 || l[0].Level != "warning" {
		t.Errorf("over the edge, sliced: %+v", l)
	}
	if l := towerFindings(towerMeta(chuck(153, 146, 100, 180), 165, 200), 0); len(l) != 0 {
		t.Errorf("sliced with the tower near the parts: %+v", l)
	}
	// No room on the bed: said, but no repair.
	full := towerFindings(towerMeta(chuck(170, 160, 158, 300), 165, 250), codeConflict)
	if len(full) != 1 || full[0].Fix != "" {
		t.Errorf("no room: %+v", full)
	}
}

func TestWallAngle(t *testing.T) {
	in := writeZip(t, map[string]string{
		"Metadata/project_settings.config": `{"wall_generator": "arachne", "wall_transition_angle": "59"}`,
		"Metadata/model_settings.config":   `<config><object id="1"><metadata key="wall_transition_angle" value="57"/></object><object id="2"><metadata key="wall_transition_angle" value="20"/></object></config>`,
	})
	spacing := &slicer.Failure{Code: codeSlicing, Reasons: []string{"Flow::spacing() produced negative spacing."}}
	list := findIssues(in, Meta{}, spacing, nil)
	if len(list) != 2 || list[0].Text != spacing.Reasons[0] || list[1].Fix != FixWallAngle {
		t.Fatalf("findings %+v", list)
	}
	other := &slicer.Failure{Code: codeSlicing, Reasons: []string{"Object can't be printed for empty layer"}}
	if list := findIssues(in, Meta{}, other, nil); len(list) != 1 {
		t.Errorf("another reason: %+v", list)
	}
	out := filepath.Join(t.TempDir(), "out.3mf")
	if err := repairProject(in, out, []string{FixWallAngle}); err != nil {
		t.Fatal(err)
	}
	if f := wallAngleFinding(out); f != nil {
		t.Errorf("still there: %+v", f)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		b, _ := readZipFile(f)
		if f.Name == "Metadata/model_settings.config" && !strings.Contains(string(b), `value="20"`) {
			t.Errorf("a good angle was changed: %s", b)
		}
	}
}

// TestRepairLocalFiles slices broken projects, repairs and slices them again
// with Bambu Studio: FARM_REPAIR=D:/x/broken*.3mf
func TestRepairLocalFiles(t *testing.T) {
	pattern := os.Getenv("FARM_REPAIR")
	if pattern == "" {
		t.Skip("FARM_REPAIR not set")
	}
	m := &Manager{slicing: &slicing{paths: slicer.Detect(slicer.Paths{})}}
	files, _ := filepath.Glob(pattern)
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			try := func(in, name string) (Meta, []Finding, error) {
				res, err := slicer.Slice(context.Background(), m.slicing.paths, "bambu", in, filepath.Join(dir, name), "o", true)
				var fail *slicer.Failure
				if errors.As(err, &fail) && fail.Code == codeSlicing && len(fail.Reasons) == 0 {
					fail.Reasons = m.orcaReasons(context.Background(), in, filepath.Join(dir, name), "o", true)
				}
				meta, _ := Read(in)
				return meta, findIssues(in, meta, err, res.Messages), err
			}
			_, list, err := try(f, "a")
			t.Logf("before: %v", err)
			var fixes []string
			for _, fd := range list {
				t.Logf("  %s %s: %s -> %s", fd.Level, fd.Code, fd.Text, fd.FixText)
				if fd.Fix != "" {
					fixes = append(fixes, fd.Fix)
				}
			}
			if len(fixes) == 0 {
				return
			}
			out := filepath.Join(dir, "fixed.3mf")
			if err := repairProject(f, out, fixes); err != nil {
				t.Fatal(err)
			}
			_, list, err = try(out, "b")
			t.Logf("after: %v %+v", err, list)
			if err != nil {
				t.Fail()
			}
		})
	}
}

// TestEdgeLocalFiles looks for wipe towers over the edge in real projects: FARM_EDGE_GLOB=D:/x/*/*.3mf
func TestEdgeLocalFiles(t *testing.T) {
	pattern := os.Getenv("FARM_EDGE_GLOB")
	if pattern == "" {
		t.Skip("FARM_EDGE_GLOB not set")
	}
	for _, g := range strings.Split(pattern, ";") {
		files, _ := filepath.Glob(g)
		for _, f := range files {
			t.Run(filepath.Base(f), func(t *testing.T) {
				t.Parallel()
				m, _ := Read(f)
				for _, fd := range towerFindings(m, 0) {
					t.Logf("%s: %s -> %s (%+v)", f, fd.Text, fd.FixText, m.Tower)
				}
			})
		}
	}
}
