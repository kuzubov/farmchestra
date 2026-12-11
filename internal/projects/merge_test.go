package projects

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write3MF(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
}

func zipFiles(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got := map[string]string{}
	for _, zf := range zr.File {
		b, _ := readZipFile(zf)
		got[zf.Name] = string(b)
	}
	return got
}

func TestPrepareMerge(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.3mf")
	files := map[string]string{
		"Metadata/project_settings.config": `{
    "filament_colour": ["#FFFFFF", "#000000"],
    "filament_type": ["PLA", "PLA"],
    "support_filament": "2",
    "outer_wall_filament_id": "0",
    "wipe_tower_filament": "2"
}`,
		"Metadata/model_settings.config": `<config>
  <object id="2">
    <metadata key="extruder" value="2"/>
    <part id="1" subtype="normal_part"><metadata key="extruder" value="1"/></part>
    <part id="2" subtype="modifier_part"><metadata key="extruder" value="2"/></part>
    <metadata key="support_interface_filament" value="2"/>
  </object>
  <plate><metadata key="plater_id" value="1"/></plate>
</config>`,
		layerRanges:                 `<objects><object id="2"><range min_z="1" max_z="2"><option opt_key="extruder">2</option></range></object></objects>`,
		"3D/3dmodel.model":          `<model><object id="2"/></model>`,
		"3D/Objects/object_1.model": `<triangle v1="0" v2="1" v3="2" paint_color="8"/><triangle v1="1" v2="2" v3="3"/>`,
	}
	write3MF(t, in, files)

	out := filepath.Join(dir, "out.3mf")
	if err := Prepare(in, out, Changes{Merge: map[int]int{2: 1}}); err != nil {
		t.Fatal(err)
	}
	got := zipFiles(t, out)
	if ms := got["Metadata/model_settings.config"]; strings.Contains(ms, `value="2"`) {
		t.Errorf("model settings keep filament 2:\n%s", ms)
	}
	ps := got["Metadata/project_settings.config"]
	if !strings.Contains(ps, `"support_filament": "1"`) || !strings.Contains(ps, `"wipe_tower_filament": "1"`) ||
		!strings.Contains(ps, `"outer_wall_filament_id": "0"`) {
		t.Errorf("project settings:\n%s", ps)
	}
	if r := got[layerRanges]; !strings.Contains(r, `<option opt_key="extruder">1</option>`) {
		t.Errorf("height ranges: %s", r)
	}
	if o := got["3D/Objects/object_1.model"]; strings.Contains(o, "paint_color") || !strings.Contains(o, `v3="3"/>`) {
		t.Errorf("paint must go when every filament is one: %s", o)
	}

	// Three filaments, two merged: paint stays.
	files["Metadata/project_settings.config"] = `{"filament_colour": ["#FFFFFF", "#000000", "#FF0000"]}`
	write3MF(t, in, files)
	if err := Prepare(in, out, Changes{Merge: map[int]int{2: 1}}); err != nil {
		t.Fatal(err)
	}
	if o := zipFiles(t, out)["3D/Objects/object_1.model"]; !strings.Contains(o, `paint_color="8"`) {
		t.Errorf("paint of a partial merge must stay: %s", o)
	}
}
