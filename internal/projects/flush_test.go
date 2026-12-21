package projects

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeFlushData writes a small copy of Bambu Studio's flush data folder.
func writeFlushData(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	table := "colors\n#000000 #FFFFFF #C12E1F\nsrc dst flush\n#000000 #FFFFFF 900\n#FFFFFF #000000 90\n"
	for _, name := range []string{"flush_data_dual_standard.txt", "flush_data_dual_highflow.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(table), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pairs := `{"version": 1, "pairs": [{"from": "GFA00", "to": "GFG00", "purge": 500}]}`
	if err := os.WriteFile(filepath.Join(dir, "flush_data_material_pair.json"), []byte(pairs), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// h2sSettings are the flush settings of a Bambu Studio project for the H2S.
func h2sSettings(colours []string, matrix []string) []byte {
	c := map[string]any{
		"filament_colour":                        colours,
		"flush_volumes_matrix":                   matrix,
		"filament_ids":                           []string{"OFXIbw5D", "OFXIbw5D"},
		"filament_diameter":                      []string{"1.75", "1.75"},
		"extruder_type":                          []string{"Direct Drive"},
		"nozzle_volume_type":                     []string{"Standard"},
		"printer_extruder_id":                    []string{"1", "1", "1"},
		"printer_extruder_variant":               []string{"Direct Drive Standard", "Direct Drive High Flow", "Direct Drive E3D High Flow"},
		"nozzle_volume":                          []string{"145", "148", "148"},
		"nozzle_flush_dataset":                   []string{"1", "2", "2"},
		"enable_long_retraction_when_cut":        "2",
		"long_retractions_when_cut":              []string{"0", "0", "0"},
		"retraction_distances_when_cut":          []string{"18", "18", "18"},
		"filament_self_index":                    []string{"1", "1", "1", "2", "2", "2"},
		"filament_extruder_variant":              []string{"Direct Drive Standard", "Direct Drive High Flow", "Direct Drive E3D High Flow", "Direct Drive Standard", "Direct Drive High Flow", "Direct Drive E3D High Flow"},
		"filament_long_retractions_when_cut":     []string{"nil", "nil", "nil", "nil", "nil", "nil"},
		"filament_retraction_distances_when_cut": []string{"nil", "nil", "nil", "nil", "nil", "nil"},
	}
	b, _ := json.MarshalIndent(c, "", "    ")
	return b
}

func listOf(t *testing.T, b []byte, key string) []string {
	t.Helper()
	var c map[string]any
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return settingList(c, key)
}

// The P0043 case: a white net with black text, printed as a black net with
// white text. The flush before the white is the long black-to-white one now.
func TestRecolourSwappedColours(t *testing.T) {
	dir := writeFlushData(t)
	in := h2sSettings([]string{"#FFFFFF", "#161616"}, []string{"0", "90", "900", "0"})
	out, changed, err := recolour(in, map[int]string{1: "000000", 2: "FFFFFFFF"}, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed, []int{1, 2}) {
		t.Fatalf("changed = %v", changed)
	}
	if got := listOf(t, out, "filament_colour"); !reflect.DeepEqual(got, []string{"#000000", "#FFFFFF"}) {
		t.Fatalf("colours = %v", got)
	}
	if got := listOf(t, out, "flush_volumes_matrix"); !reflect.DeepEqual(got, []string{"0", "900", "90", "0"}) {
		t.Fatalf("matrix = %v", got)
	}
}

// Spools of (nearly) the project's colours change nothing, and nothing changes
// without Bambu Studio's flush data.
func TestRecolourSameColours(t *testing.T) {
	dir := writeFlushData(t)
	in := h2sSettings([]string{"#FFFFFF", "#000000"}, []string{"0", "77", "888", "0"})
	out, changed, err := recolour(in, map[int]string{1: "FEFEFE", 2: "010101"}, dir, false)
	if err != nil || len(changed) != 0 || string(out) != string(in) {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	out, changed, err = recolour(in, map[int]string{1: "000000"}, filepath.Join(dir, "missing"), false)
	if err != nil || len(changed) != 0 || string(out) != string(in) {
		t.Fatalf("no data: changed = %v, err = %v", changed, err)
	}
}

// One filament of another colour: only its row and column are worked out
// again; the volumes between the others stay as the project has them.
func TestRecolourOneFilament(t *testing.T) {
	dir := writeFlushData(t)
	c := map[string]any{}
	_ = json.Unmarshal(h2sSettings(nil, nil), &c)
	c["filament_colour"] = []string{"#FFFFFF", "#000000", "#00AE42"}
	c["filament_ids"] = []string{"A", "B", "C"}
	c["filament_diameter"] = []string{"1.75", "1.75", "1.75"}
	c["filament_self_index"] = []string{"1", "2", "3"}
	c["filament_extruder_variant"] = []string{"Direct Drive Standard", "Direct Drive Standard", "Direct Drive Standard"}
	c["flush_volumes_matrix"] = []string{"0", "11", "12", "21", "0", "23", "31", "32", "0"}
	in, _ := json.Marshal(c)
	out, changed, err := recolour(in, map[int]string{2: "#FFFFFF"}, dir, false)
	if err != nil || !reflect.DeepEqual(changed, []int{2}) {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	m := listOf(t, out, "flush_volumes_matrix")
	// White to white: the table has no such pair; the formula gives its 60
	// at least, plus the nozzle's 145.
	if m[1] != "205" || m[3] != "205" {
		t.Fatalf("white-white = %s/%s, matrix %v", m[1], m[3], m)
	}
	if m[2] != "12" || m[6] != "31" {
		t.Fatalf("untouched pairs changed: %v", m)
	}
}

func TestFlushVolumeFormula(t *testing.T) {
	d := &flushData{tables: map[int]*flushTable{}, measured: map[[2]string]float64{{"GFA00", "GFG00"}: 500}}
	white, black := rgb{255, 255, 255}, rgb{0, 0, 0}
	if v := d.flushByColour(white, black, 0); v != 80 {
		t.Fatalf("white to black = %v", v)
	}
	if v := d.flushByColour(black, white, 0); v != 560 {
		t.Fatalf("black to white = %v", v)
	}
	// Dataset 1, no table: formula x1.3 into black, plus the nozzle; at most 900.
	if v := d.flushVolume(white, black, "", "", 145, 1); v != 249 {
		t.Fatalf("white to black, dataset 1 = %d", v)
	}
	if v := d.flushVolume(black, white, "", "", 500, 1); v != maxFlushVolume {
		t.Fatalf("black to white = %d, want the 900 cap", v)
	}
	// A measured pair raises the volume.
	if v := d.flushVolume(white, black, "GFA00", "GFG00", 145, 1); v != 500 {
		t.Fatalf("measured pair = %d", v)
	}
}

// CIEDE2000 test data of Sharma, Wu and Dalal (2005).
func TestDeltaE00(t *testing.T) {
	cases := []struct {
		a, b lab
		want float64
	}{
		{lab{50, 2.6772, -79.7751}, lab{50, 0, -82.7485}, 2.0425},
		{lab{50, 2.5, 0}, lab{73, 25, -18}, 27.1492},
		{lab{2.0776, 0.0795, -1.1350}, lab{0.9033, -0.0636, -0.5514}, 0.9082},
	}
	for _, c := range cases {
		if got := deltaE00(c.a, c.b); math.Abs(got-c.want) > 1e-3 {
			t.Errorf("deltaE00(%v, %v) = %.4f, want %.4f", c.a, c.b, got, c.want)
		}
	}
}

// Two nozzles (H2D): each part of the matrix with the nozzle's own volume.
func TestNozzleFlushTwoNozzles(t *testing.T) {
	c := map[string]any{}
	b, _ := json.Marshal(map[string]any{
		"extruder_type":                   []string{"Direct Drive", "Direct Drive"},
		"nozzle_volume_type":              []string{"Standard", "High Flow"},
		"printer_extruder_id":             []string{"1", "1", "2", "2"},
		"printer_extruder_variant":        []string{"Direct Drive Standard", "Direct Drive High Flow", "Direct Drive Standard", "Direct Drive High Flow"},
		"nozzle_volume":                   []string{"130", "133", "145", "148"},
		"nozzle_flush_dataset":            []string{"1", "2", "1", "2"},
		"enable_long_retraction_when_cut": "2",
		"long_retractions_when_cut":       []string{"1", "1", "1", "1"},
		"retraction_distances_when_cut":   []string{"10", "10", "10", "10"},
		"filament_diameter":               []string{"1.75"},
	})
	_ = json.Unmarshal(b, &c)
	set, mins, ok := nozzleFlush(c, 0, 1)
	// Long retraction on: 10 mm of 1.75 mm filament (24.05 mm3) less to flush.
	if !ok || set != 1 || !reflect.DeepEqual(mins, []int{105}) {
		t.Fatalf("nozzle 1: %d %v %v", set, mins, ok)
	}
	set, mins, ok = nozzleFlush(c, 1, 1)
	if !ok || set != 2 || !reflect.DeepEqual(mins, []int{123}) {
		t.Fatalf("nozzle 2: %d %v %v", set, mins, ok)
	}
}

// A project switched from the H2S to the A2L: every volume is worked out
// again for the A2L's nozzle, also when the spools have the project's colours.
func TestRecolourSwitched(t *testing.T) {
	dir := writeFlushData(t)
	c := map[string]any{}
	_ = json.Unmarshal(h2sSettings([]string{"#FFFFFF", "#000000"}, []string{"0", "90", "900", "0"}), &c)
	c["printer_extruder_id"] = []string{"1"}
	c["printer_extruder_variant"] = []string{"Direct Drive Standard"}
	c["nozzle_volume"] = []string{"92"}
	c["nozzle_flush_dataset"] = []string{"0"}
	c["long_retractions_when_cut"] = []string{"0"}
	c["retraction_distances_when_cut"] = []string{"18"}
	c["filament_self_index"] = []string{"1", "2"}
	c["filament_extruder_variant"] = []string{"Direct Drive Standard", "Direct Drive Standard"}
	c["filament_long_retractions_when_cut"] = []string{"1", "1"}
	in, _ := json.Marshal(c)
	out, changed, err := recolour(in, nil, dir, true)
	if err != nil || len(changed) != 0 {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	// No standard table here: the formula (80 and 560) plus the nozzle's 92
	// less 18 mm of long retraction (43 mm3).
	if got := listOf(t, out, "flush_volumes_matrix"); !reflect.DeepEqual(got, []string{"0", "128", "608", "0"}) {
		t.Fatalf("matrix = %v", got)
	}
	if got := listOf(t, out, "filament_colour"); !reflect.DeepEqual(got, []string{"#FFFFFF", "#000000"}) {
		t.Fatalf("colours = %v", got)
	}
}
