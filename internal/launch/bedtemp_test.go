package launch

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
)

func TestMinBedTemp(t *testing.T) {
	for kind, want := range map[string]int{
		"PETG": 55, "petg-cf": 55, "PETG HF": 55, "PCTG": 55, "PET": 55, "ABS": 75, "ASA-CF": 75, "PC": 85,
		"PLA": 0, "TPU": 0, "PA-CF": 0, "PVA": 0, "": 0,
	} {
		if got := minBedTemp(kind); got != want {
			t.Errorf("%q: %d, want %d", kind, got, want)
		}
	}
}

func TestFirstLayerBed(t *testing.T) {
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	p := presets.Preset{Name: "CR-PETG @K2 Plus-all", Config: map[string]json.RawMessage{
		"supertack_plate_temp_initial_layer": raw([]string{"35"}),
		"supertack_plate_temp":               raw([]string{"35"}),
		"cool_plate_temp":                    raw([]string{"70"}),
	}}
	if got := firstLayerBed(p, "supertack_plate"); got != 35 {
		t.Fatalf("supertack %d", got)
	}
	if got := firstLayerBed(p, "cool_plate"); got != 70 {
		t.Fatalf("cool falls back to the later layers: %d", got)
	}
	var r Result
	if !bedTooCold(&r, 1, "PETG", "PETG", 35, "Cool Plate SuperTack") || len(r.Problems) != 1 || r.Problems[0].Code != "plate_temp" {
		t.Fatalf("35 C for PETG must stop the print: %+v", r.Problems)
	}
	if bedTooCold(&r, 1, "PETG", "PETG", 60, "Cool Plate SuperTack") {
		t.Fatal("60 C is Bambu's own PETG temperature on SuperTack")
	}
}

// A file sliced with a cold bed for its PETG on the printer's plate is stopped.
func TestCheckPlateTooCold(t *testing.T) {
	m := projects.Meta{BedType: "Supertack Plate", PlateTemps: map[string][]int{"supertack_plate": {35, 45}}}
	used := []projects.Filament{{Slot: 1, Type: "PETG", Color: "B9D9EB"}, {Slot: 2, Type: "PLA"}}
	st := printer.Status{Plate: &printer.PlateState{Type: "supertack"}}
	var r Result
	checkPlate(&r, m, used, st)
	if len(r.Problems) != 1 || r.Problems[0].Code != "plate_temp" || !strings.Contains(r.Problems[0].Text, "35 C") {
		t.Fatalf("problems %+v", r.Problems)
	}
}
