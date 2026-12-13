package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/presets"
)

type fakePresets []presets.Preset

func (f fakePresets) All(typ string) []presets.Preset {
	var out []presets.Preset
	for _, p := range f {
		if p.Type == typ {
			out = append(out, p)
		}
	}
	return out
}
func (f fakePresets) Stamp() time.Time { return time.Time{} }

func preset(typ, name string, kv map[string]any) presets.Preset {
	cfg := map[string]json.RawMessage{}
	for k, v := range kv {
		b, _ := json.Marshal(v)
		cfg[k] = b
	}
	return presets.Preset{Type: typ, Name: name, Config: cfg}
}

func farmPresets() fakePresets {
	h2s := "Bambu Lab H2S 0.4 nozzle"
	a2l := "Bambu Lab A2L 0.4 nozzle"
	return fakePresets{
		preset(presets.Machine, h2s, map[string]any{"printer_model": "Bambu Lab H2S", "nozzle_diameter": []string{"0.4"},
			"printable_area": []string{"0x0", "340x0", "340x320", "0x320"}, "printable_height": "325"}),
		preset(presets.Machine, a2l, map[string]any{"printer_model": "Bambu Lab A2L", "nozzle_diameter": []string{"0.4"},
			"printable_area": []string{"0x0", "330x0", "330x320", "0x320"}, "printable_height": "325"}),
		preset(presets.Process, "0.20mm Standard @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"layer_height": "0.2", "sparse_infill_density": "15%", "wall_loops": "2"}),
		preset(presets.Process, "0.24mm Standard @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"layer_height": "0.24", "sparse_infill_density": "15%", "wall_loops": "2"}),
		preset(presets.Process, "0.20mm Standard @BBL A2L", map[string]any{"compatible_printers": []string{a2l},
			"layer_height": "0.2", "sparse_infill_density": "15%", "wall_loops": "2"}),
		preset(presets.Filament, "Bambu PLA Basic @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PLA"}, "nozzle_temperature": []string{"220", "220"}}),
		preset(presets.Filament, "Generic PETG @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PETG"}, "nozzle_temperature": []string{"250", "250"}}),
	}
}

// A project for the H2D (two nozzles, 350 mm bed) switched to the H2S.
func h2dMeta() Meta {
	return Meta{PrinterModel: "Bambu Lab H2D", Nozzle: 0.4, Nozzles: []float64{0.4, 0.4}, LayerHeight: 0.2,
		PrintProfile: "0.20mm Fine @BBL H2D", Bed: &Box{MaxX: 350, MaxY: 320},
		Filaments: []Filament{{Slot: 1, Type: "PLA", Profile: "Bambu PLA Basic @BBL H2D 0.4 nozzle"},
			{Slot: 2, Type: "PETG", Profile: "Bambu PETG HF @BBL H2D 0.4 nozzle"}},
		Plates: []Plate{{Index: 1, Box: &Box{MinX: 10, MaxX: 335, MinY: 20, MaxY: 300, MaxZ: 30}}}}
}

func TestPlanSwitch(t *testing.T) {
	ps := farmPresets()
	sw := PlanSwitch(h2dMeta(), "Bambu Lab H2S", ps)
	if !sw.OK() || sw.Machine != "Bambu Lab H2S 0.4 nozzle" || sw.Process != "0.20mm Standard @BBL H2S" ||
		sw.ProcessFrom != "0.20mm Fine @BBL H2D" || strings.Join(sw.Filaments, ",") != "Bambu PLA Basic @BBL H2S,Generic PETG @BBL H2S" {
		t.Fatalf("H2S %+v", sw)
	}
	// 325 mm wide on a 330 mm bed: centred it fits; a wider plate does not.
	m := h2dMeta()
	if sw := PlanSwitch(m, "Bambu Lab A2L", ps); sw.Problem != "no_filament" {
		t.Fatalf("A2L without filaments %+v", sw)
	}
	m.Plates[0].Box.MinX = 2
	if sw := PlanSwitch(m, "Bambu Lab A2L", ps); sw.Problem != "does_not_fit" || !strings.Contains(sw.Text, "Plate 1") {
		t.Fatalf("too wide %+v", sw)
	}
	if sw := PlanSwitch(h2dMeta(), "Creality K2 Plus", ps); sw.Problem != "no_presets" {
		t.Fatalf("no K2 presets %+v", sw)
	}
	m = h2dMeta()
	m.Nozzles = []float64{0.4, 0.2}
	if sw := PlanSwitch(m, "Bambu Lab H2S", ps); sw.Problem != "nozzles" {
		t.Fatalf("mixed nozzles %+v", sw)
	}
}

func TestSwitchSettings(t *testing.T) {
	src := map[string]any{
		"printer_model": "Bambu Lab H2D", "printer_settings_id": "Bambu Lab H2D 0.4 nozzle",
		"print_settings_id": "0.20mm Fine @BBL H2D", "nozzle_diameter": []string{"0.4", "0.4"},
		"printable_area":       []string{"0x0", "350x0", "350x320", "0x320"},
		"filament_settings_id": []string{"a", "b"}, "filament_type": []string{"PLA", "PETG"},
		"nozzle_temperature": []string{"215", "215", "245", "245"}, "filament_colour": []string{"#FFFFFF", "#000000"},
		"sparse_infill_density": "10%", "wall_loops": "3",
		"different_settings_to_system": []string{"sparse_infill_density", "nozzle_temperature", "", "nozzle_offset"},
		"flush_volumes_matrix":         []string{"0", "1", "2", "0", "0", "1", "2", "0"},
		"extruder_nozzle_stats":        []string{"Standard#1", "Standard#1"}, "filament_map": []string{"1", "2"},
		"wipe_tower_x": []string{"300"}, "wipe_tower_y": []string{"250"},
	}
	b, _ := json.Marshal(src)
	sw := PlanSwitch(h2dMeta(), "Bambu Lab H2S", farmPresets())
	out, err := switchSettings(b, sw)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(out, &c); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"printer_model": "Bambu Lab H2S", "printer_settings_id": "Bambu Lab H2S 0.4 nozzle",
		"print_settings_id":     "0.20mm Standard @BBL H2S",
		"sparse_infill_density": "10%", // the person's change stays
		"wall_loops":            "2",   // the preset's value
		"filament_settings_id":  "[Bambu PLA Basic @BBL H2S Generic PETG @BBL H2S]",
		// one block per filament; filament 1 keeps its own temperature
		"nozzle_temperature":           "[215 215 250 250]",
		"filament_colour":              "[#FFFFFF #000000]",
		"flush_volumes_matrix":         "[0 1 2 0]",
		"extruder_nozzle_stats":        "[Standard#1]",
		"filament_map":                 "[1 1]",
		"wipe_tower_x":                 "[295.000]",
		"different_settings_to_system": "[sparse_infill_density nozzle_temperature  ]",
	}
	for k, v := range want {
		if got := strings.Trim(strings.ReplaceAll(toString(c[k]), "\"", ""), " "); got != v {
			t.Errorf("%s = %s, want %s", k, got, v)
		}
	}
}

func toString(v any) string {
	switch x := v.(type) {
	case []any:
		parts := make([]string, len(x))
		for i, p := range x {
			parts[i] = toString(p)
		}
		return "[" + strings.Join(parts, " ") + "]"
	case string:
		return x
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestShiftLayout(t *testing.T) {
	settings := []byte(`<config>
  <plate><metadata key="plater_id" value="1"/><model_instance><metadata key="object_id" value="2"/><metadata key="instance_id" value="0"/></model_instance></plate>
  <plate><metadata key="plater_id" value="2"/><model_instance><metadata key="object_id" value="4"/><metadata key="instance_id" value="0"/></model_instance></plate>
</config>`)
	model := []byte(`<build><item objectid="2" transform="1 0 0 0 1 0 0 0 1 170 160 0" printable="1"/><item objectid="4" transform="1 0 0 0 1 0 0 0 1 578 160 0"/></build>`)
	from, to := Box{MaxX: 340, MaxY: 320}, Box{MaxX: 350, MaxY: 320}
	dx0, dy0 := centreShift(from, to)
	got := string(shiftLayout(model, settings, from, to, dx0, dy0))
	// Plate 2 starts at 408 on the H2S and at 420 on the H2D; both plates move 5 mm to stay centred.
	if !strings.Contains(got, `transform="1 0 0 0 1 0 0 0 1 175 160 0"`) || !strings.Contains(got, `transform="1 0 0 0 1 0 0 0 1 595 160 0"`) {
		t.Fatalf("shifted: %s", got)
	}
	if plateCols(3) != 2 || plateCols(4) != 2 || plateCols(5) != 3 || plateCols(1) != 1 {
		t.Fatal("plate columns")
	}
}

func TestPrintedObjects(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plate_1.gcode")
	gcode := "EXCLUDE_OBJECT_DEFINE NAME=My_part_2_id_0_copy_0 CENTER=175,175 POLYGON=[[1,2]]\n" +
		"EXCLUDE_OBJECT_DEFINE NAME=Cube_id_1_copy_0 CENTER=1,1\n" +
		"; printing object Bambu name id:3 copy 0\n"
	if err := os.WriteFile(file, []byte(gcode), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := printedObjects(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"My part.2", "Cube", "Bambu name"} {
		if !got[objectKey(n)] {
			t.Errorf("%q not found in %v", n, got)
		}
	}
	if got[objectKey("Other")] {
		t.Error("Other found")
	}
}

func TestOwnFit(t *testing.T) {
	m := Meta{PrinterModel: "Bambu Lab H2S", Bed: &Box{MaxX: 340, MaxY: 320}, BuildHeight: 340,
		Plates: []Plate{{Index: 1, Box: &Box{MinX: 0.1, MaxX: 339.9, MinY: -9.9, MaxY: 329.9, MaxZ: 36}}}}
	if txt := OwnFit(m); !strings.Contains(txt, "Plate 1 does not fit on Bambu Lab H2S") {
		t.Fatalf("too big: %q", txt)
	}
	m.Plates[0].Box = &Box{MinX: 10, MaxX: 330, MinY: 10, MaxY: 310, MaxZ: 36}
	if txt := OwnFit(m); txt != "" {
		t.Fatalf("fits: %q", txt)
	}
}

func TestFitShiftNozzleArea(t *testing.T) {
	// Paper A4 "frame": 5..323 on the H2S bed; the H2D left nozzle reaches 0..325.
	h2s, left := Box{MaxX: 340, MaxY: 320}, Box{MaxX: 325, MaxY: 320}
	frame := Box{MinX: 5, MinY: 5, MaxX: 323, MaxY: 236, MaxZ: 15}
	if Fits(frame, h2s, left, 0) {
		t.Fatal("centred it does not fit (5 - 7.5 < 0): the case fitShift is for")
	}
	dx, dy, ok := fitShift([]Box{frame}, h2s, left, 0)
	if !ok || frame.MinX+dx < 0 || frame.MaxX+dx > 325 || dy != 0 {
		t.Fatalf("fitShift %v %v %v", dx, dy, ok)
	}
	// Both nozzles reach 25..325: 300 mm is too narrow for it.
	if _, _, ok := fitShift([]Box{frame}, h2s, Box{MinX: 25, MaxX: 325, MaxY: 320}, 0); ok {
		t.Fatal("fits the common area")
	}
	if _, _, ok := fitShift([]Box{frame}, h2s, left, 10); ok {
		t.Fatal("too high")
	}
}

func TestPlaceNozzles(t *testing.T) {
	// Paper A4 made for the H2S, switched to the H2D: the frame (318 mm wide)
	// does not fit where both nozzles reach (25..325) but fits where one does.
	// Footprints include the wipe tower above the parts.
	sw := Switch{Model: "Bambu Lab H2D",
		areas:    []Box{{MaxX: 325, MaxY: 320}, {MinX: 25, MaxX: 350, MaxY: 320}},
		from:     Box{MaxX: 340, MaxY: 320},
		physical: []int{1, 0}, // logical 1 = left (printer extruder 1), 2 = right (0)
		plates: []Box{{MinX: 5, MinY: 5, MaxX: 323, MaxY: 270, MaxZ: 15},
			{MinX: 13, MinY: 30, MaxX: 310, MaxY: 268.6, MaxZ: 1}},
	}
	inside := func(a Box) bool {
		for _, p := range sw.plates {
			if p.MinX+sw.dx < a.MinX-0.05 || p.MaxX+sw.dx > a.MaxX+0.05 || p.MinY+sw.dy < a.MinY-0.05 || p.MaxY+sw.dy > a.MaxY+0.05 {
				return false
			}
		}
		return true
	}
	// The AMS feeds the right nozzle only: every filament goes through it.
	if err := sw.Place(nil, []int{0}); err != nil || sw.Nozzle != 2 || !inside(sw.areas[1]) {
		t.Fatalf("AMS right: %v nozzle %d dx %v", err, sw.Nozzle, sw.dx)
	}
	// No AMS known: the first nozzle that fits.
	if err := sw.Place(nil, nil); err != nil || sw.Nozzle != 1 || !inside(sw.areas[0]) {
		t.Fatalf("no hint: %v nozzle %d", err, sw.Nozzle)
	}
	// At a print: the loaded slots feed the right nozzle.
	if err := sw.Place([]int{0}, nil); err != nil || sw.Nozzle != 2 || !inside(sw.areas[1]) {
		t.Fatalf("slots right: %v nozzle %d", err, sw.Nozzle)
	}
	// Filaments loaded for both nozzles: only 300 mm both reach.
	if err := sw.Place([]int{0, 1}, nil); err == nil {
		t.Fatal("both nozzles: want does not fit")
	}
	// A narrow project fits where both reach: no nozzle is forced.
	sw.plates = []Box{{MinX: 100, MinY: 100, MaxX: 200, MaxY: 200, MaxZ: 5}}
	if err := sw.Place(nil, []int{0, 1}); err != nil || sw.Nozzle != 0 {
		t.Fatalf("narrow: %v nozzle %d", err, sw.Nozzle)
	}
}

func TestPlaceOwnLayout(t *testing.T) {
	// A project made for the H2D (P0030 Bastille plate): 320 mm wide in the
	// middle of the bed (15..335), where neither nozzle reaches all of it.
	bed := Box{MaxX: 350, MaxY: 320}
	own := func(plates ...Box) Switch {
		return Switch{Model: "Bambu Lab H2D", own: true, bed: bed, from: bed,
			areas:    []Box{{MaxX: 325, MaxY: 320}, {MinX: 25, MaxX: 350, MaxY: 320}},
			physical: []int{1, 0}, plates: plates}
	}
	sw := own(Box{MinX: 15, MaxX: 335, MaxY: 320, MaxZ: 20})
	// Slots on the right nozzle: moved right just enough, every filament there.
	if err := sw.Place([]int{0}, nil); err != nil || sw.Nozzle != 2 || sw.dx != 10 || sw.dy != 0 {
		t.Fatalf("right: %v nozzle %d dx %v dy %v", err, sw.Nozzle, sw.dx, sw.dy)
	}
	// Slots on the left nozzle: moved left.
	if err := sw.Place([]int{1}, nil); err != nil || sw.Nozzle != 1 || sw.dx != -10 {
		t.Fatalf("left: %v nozzle %d dx %v", err, sw.Nozzle, sw.dx)
	}
	// Slots on both nozzles: 300 mm both reach is too narrow.
	if err := sw.Place([]int{0, 1}, nil); err == nil {
		t.Fatal("both nozzles: want does not fit")
	}
	// Background slicing, AMS on the right nozzle: that one.
	if err := sw.Place(nil, []int{0}); err != nil || sw.Nozzle != 2 || sw.dx != 10 {
		t.Fatalf("AMS right: %v nozzle %d dx %v", err, sw.Nozzle, sw.dx)
	}
	// A layout both nozzles reach stays where its maker put it, nozzles free,
	// even with an AMS on one nozzle only.
	sw = own(Box{MinX: 40, MinY: 10, MaxX: 200, MaxY: 100, MaxZ: 5})
	if err := sw.Place(nil, []int{0}); err != nil || sw.Nozzle != 0 || sw.dx != 0 || sw.dy != 0 {
		t.Fatalf("fits: %v nozzle %d dx %v dy %v", err, sw.Nozzle, sw.dx, sw.dy)
	}
	if err := sw.Place([]int{0, 1}, nil); err != nil || sw.Nozzle != 0 || sw.dx != 0 {
		t.Fatalf("fits, both nozzles: %v nozzle %d dx %v", err, sw.Nozzle, sw.dx)
	}
	// One nozzle: the layout it reaches stays too.
	if err := sw.Place([]int{0}, nil); err != nil || sw.Nozzle != 2 || sw.dx != 0 {
		t.Fatalf("fits, right: %v nozzle %d dx %v", err, sw.Nozzle, sw.dx)
	}
}
