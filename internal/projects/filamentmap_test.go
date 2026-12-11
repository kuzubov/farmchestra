package projects

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithNozzles(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.3mf")
	f, _ := os.Create(in)
	zw := zip.NewWriter(f)
	files := map[string]string{
		"Metadata/project_settings.config": `{
    "filament_map": ["1", "1", "2"],
    "filament_map_mode": "Auto For Flush",
    "filament_type": ["PLA", "PLA", "PETG"],
    "physical_extruder_map": ["1", "0"]
}`,
		"Metadata/model_settings.config": `<config>
  <plate>
    <metadata key="plater_id" value="1"/>
    <metadata key="filament_map_mode" value="Auto For Flush"/>
  </plate>
  <plate>
    <metadata key="plater_id" value="2"/>
  </plate>
</config>`,
		"3D/3dmodel.model": "model",
	}
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()

	out := filepath.Join(dir, "out.3mf")
	// Filament 1 on printer extruder 0 (right, logical 2), filament 2 on 1 (left, logical 1).
	if err := WithNozzles(in, out, map[int]int{1: 0, 2: 1}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got := map[string]string{}
	for _, zf := range zr.File {
		b, _ := readZipFile(zf)
		got[zf.Name] = string(b)
	}
	ps := got["Metadata/project_settings.config"]
	if !strings.Contains(ps, `"filament_map": ["2", "1", "2"]`) || !strings.Contains(ps, `"filament_map_mode": "Manual"`) {
		t.Errorf("project settings:\n%s", ps)
	}
	ms := got["Metadata/model_settings.config"]
	if strings.Count(ms, `<metadata key="filament_map_mode" value="Manual"/>`) != 2 ||
		strings.Count(ms, `<metadata key="filament_maps" value="2 1 2"/>`) != 2 {
		t.Errorf("model settings:\n%s", ms)
	}
	if got["3D/3dmodel.model"] != "model" {
		t.Error("other files must stay as they are")
	}
	if err := WithNozzles(in, out, map[int]int{4: 0}); err == nil {
		t.Error("a filament the project does not have must be refused")
	}
}

func TestPrepareBedType(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.3mf")
	f, _ := os.Create(in)
	zw := zip.NewWriter(f)
	for name, body := range map[string]string{
		"Metadata/project_settings.config": `{
    "curr_bed_type": "Supertack Plate",
    "filament_type": ["PLA"],
    "nozzle_diameter": ["0.4", "0.4"],
    "supertack_plate_temp": ["45"],
    "supertack_plate_temp_initial_layer": ["45"],
    "textured_plate_temp": ["65"],
    "eng_plate_temp": ["0"]
}`,
		"Metadata/model_settings.config": `<config><plate><metadata key="curr_bed_type" value="Supertack Plate"/></plate></config>`,
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()

	m, _ := Read(in)
	if m.BedType != "Supertack Plate" || m.PlateTemps["textured_plate"][0] != 65 || m.PlateTemps["eng_plate"][0] != 0 ||
		len(m.PlateTemps) != 3 || len(m.Nozzles) != 2 || m.V != MetaVersion {
		t.Fatalf("meta: %+v", m)
	}
	out := filepath.Join(dir, "out.3mf")
	if err := Prepare(in, out, Changes{BedType: "Textured PEI Plate"}); err != nil {
		t.Fatal(err)
	}
	if m, _ = Read(out); m.BedType != "Textured PEI Plate" {
		t.Fatalf("bed type after: %q", m.BedType)
	}
	zr, _ := zip.OpenReader(out)
	defer zr.Close()
	for _, zf := range zr.File {
		b, _ := readZipFile(zf)
		if zf.Name == "Metadata/model_settings.config" && !strings.Contains(string(b), `value="Textured PEI Plate"`) {
			t.Errorf("plate bed type: %s", b)
		}
	}
}
