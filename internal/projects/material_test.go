package projects

import (
	"encoding/json"
	"testing"

	"github.com/kuzubov/farmchestra/internal/presets"
)

func TestFilamentFor(t *testing.T) {
	h2s := "Bambu Lab H2S 0.4 nozzle"
	ps := fakePresets{
		preset(presets.Filament, "Elas PETG Basic @System", map[string]any{"filament_type": []string{"PETG"},
			"filament_vendor": []string{"Elas"}}),
		preset(presets.Filament, "Generic PETG HF @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PETG"}, "filament_vendor": []string{"Generic"}}),
		preset(presets.Filament, "Bambu PETG HF @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PETG"}, "filament_vendor": []string{"Bambu Lab"}}),
		preset(presets.Filament, "Bambu PETG Basic @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PETG"}, "filament_vendor": []string{"Bambu Lab"}}),
		preset(presets.Filament, "Bambu PLA Glow @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PLA"}, "filament_vendor": []string{"Bambu Lab"}}),
	}
	for _, c := range []struct {
		l    Loaded
		want string
	}{
		{Loaded{Type: "PETG", Brand: "PETG HF"}, "Bambu PETG HF @BBL H2S"},
		{Loaded{Type: "PETG"}, "Bambu PETG Basic @BBL H2S"},
		{Loaded{Type: "PETG", Brand: "Unknown"}, "Bambu PETG Basic @BBL H2S"},
		{Loaded{Type: "PLA", Brand: "PLA Glow"}, "Bambu PLA Glow @BBL H2S"},
		{Loaded{Type: "ASA"}, ""},
	} {
		p, ok := FilamentFor(ps, h2s, c.l)
		if p.Name != c.want || ok != (c.want != "") {
			t.Errorf("%+v: got %q %v, want %q", c.l, p.Name, ok, c.want)
		}
	}
}

// On the project's own model only the changed filament takes its preset;
// process settings and the other filament keep the project's values.
func TestMaterialKeepsProject(t *testing.T) {
	src := map[string]any{
		"printer_model": "Bambu Lab H2S", "printer_settings_id": "My H2S", "print_settings_id": "My process",
		"nozzle_diameter": []string{"0.4"}, "printable_area": []string{"0x0", "340x0", "340x320", "0x320"},
		"filament_settings_id": []string{"Bambu PLA Basic @BBL H2S", "Bambu PLA Basic @BBL H2S"},
		"filament_type":        []string{"PLA", "PLA"}, "nozzle_temperature": []string{"215", "215", "222", "222"},
		"filament_self_index": []string{"1", "1", "2", "2"}, "filament_colour": []string{"#FFFFFF", "#000000"},
		"sparse_infill_density": "10%", "wall_loops": "5",
		"different_settings_to_system": []string{"sparse_infill_density", "nozzle_temperature", "nozzle_temperature", ""},
		"inherits_group":               []string{"", "x", "y", ""},
	}
	b, _ := json.Marshal(src)
	m := Meta{PrinterModel: "Bambu Lab H2S", Nozzle: 0.4, LayerHeight: 0.2, PrintProfile: "0.20mm Standard @BBL H2S",
		Filaments: []Filament{{Slot: 1, Type: "PLA", Profile: "Bambu PLA Basic @BBL H2S"},
			{Slot: 2, Type: "PLA", Profile: "Bambu PLA Basic @BBL H2S"}}}
	ps := farmPresets()
	sw := PlanSwitch(m, m.PrinterModel, ps)
	sw.keep = true
	petg, ok := FilamentFor(ps, sw.Machine, Loaded{Type: "PETG"})
	if !ok || sw.SetMaterial(2, petg) != nil {
		t.Fatalf("no PETG: %+v", sw)
	}
	out, err := switchSettings(b, sw)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	_ = json.Unmarshal(out, &c)
	want := map[string]string{
		"printer_settings_id": "My H2S", "print_settings_id": "My process", "wall_loops": "5",
		"sparse_infill_density": "10%",
		"filament_settings_id":  "[Bambu PLA Basic @BBL H2S Generic PETG @BBL H2S]",
		"filament_type":         "[PLA PETG]",
		// filament 1 keeps its own block, filament 2 takes the PETG preset's
		"nozzle_temperature":           "[215 215 250 250]",
		"filament_colour":              "[#FFFFFF #000000]",
		"different_settings_to_system": "[sparse_infill_density nozzle_temperature  ]",
		"inherits_group":               "[ x  ]",
	}
	for k, v := range want {
		if got := toString(c[k]); got != v {
			t.Errorf("%s = %s, want %s", k, got, v)
		}
	}
	if sw.Materials[0] != 2 {
		t.Errorf("materials %v", sw.Materials)
	}
}

// The spool's own preset: by the printer's filament id first, then by its sub
// brand of the same material; never a guess from the material alone.
func TestSpoolPreset(t *testing.T) {
	h2s := "Bambu Lab H2S 0.4 nozzle"
	ps := fakePresets{
		preset(presets.Filament, "Bambu PLA Pure @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PLA"}}),
		preset(presets.Filament, "Bambu PLA Pure @BBL A2L", map[string]any{"compatible_printers": []string{"Bambu Lab A2L 0.4 nozzle"},
			"filament_type": []string{"PLA"}}),
		preset(presets.Filament, "Bambu PLA Matte @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PLA"}}),
		preset(presets.Filament, "Bambu Support For PLA/PETG @BBL H2S", map[string]any{"compatible_printers": []string{h2s},
			"filament_type": []string{"PLA"}}),
	}
	for _, c := range []struct {
		l    Loaded
		want string
	}{
		{Loaded{Type: "PLA", Brand: "PLA Pure", Name: "Bambu PLA Pure"}, "Bambu PLA Pure @BBL H2S"},
		{Loaded{Type: "PLA-S", Name: "Bambu Support For PLA/PETG"}, "Bambu Support For PLA/PETG @BBL H2S"},
		{Loaded{Type: "PLA", Brand: "PLA Matte"}, "Bambu PLA Matte @BBL H2S"},
		{Loaded{Type: "PETG", Brand: "PLA Matte"}, ""},
		{Loaded{Type: "PLA"}, ""},
		{Loaded{Type: "PLA", Name: "Bambu PLA Palette"}, ""},
	} {
		p, ok := SpoolPreset(ps, h2s, c.l)
		if p.Name != c.want || ok != (c.want != "") {
			t.Errorf("%+v: got %q %v, want %q", c.l, p.Name, ok, c.want)
		}
	}
}

func TestSameFilament(t *testing.T) {
	m := Meta{Filaments: []Filament{{Slot: 1, Profile: "Bambu PLA Matte @BBL H2S"}, {Slot: 2, Profile: "My matte"}},
		ProfileParents: []string{"", "", "Bambu PLA Matte @BBL H2S", ""}}
	for _, c := range []struct {
		n    int
		name string
		want bool
	}{
		{1, "Bambu PLA Matte", true},
		{1, "bambu pla matte", true},
		{1, "Bambu PLA Pure", false},
		{2, "Bambu PLA Matte", true}, // the person's own preset made from it
		{2, "My matte", true},
		{3, "Bambu PLA Matte", false},
		{1, "", false},
	} {
		if got := SameFilament(m, c.n, c.name); got != c.want {
			t.Errorf("%d %q: %v", c.n, c.name, got)
		}
	}
}
