package launch

import (
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

var farm = []string{"Bambu Lab H2S", "Bambu Lab H2D", "Bambu Lab A2L", "Creality K2 Plus"}

func h2s() printer.Status {
	return printer.Status{ID: "h2s", Brand: "bambu", ProductName: "Bambu Lab H2S", Online: true,
		State: printer.StateIdle, StorageState: "ok", Plate: &printer.PlateState{Type: "textured_pei"},
		Extruders: []printer.Extruder{{ID: 0, NozzleDiameter: 0.4}},
		AMS:       []printer.AMSUnit{{ID: 0}},
		Trays: []printer.Tray{
			{Unit: 0, Slot: 0, Type: "PLA", Color: "DE4343", RemainG: -1},
			{Unit: 0, Slot: 1, Empty: true, RemainG: -1},
			{Unit: 0, Slot: 2, Type: "PLA", Color: "46A8F9", RemainG: 30, RFID: true},
		}}
}

func sliced(model string, fils ...projects.Filament) projects.Meta {
	return projects.Meta{Sliced: true, PrinterModel: model, Nozzle: 0.4, GcodePlates: []int{1},
		Filaments: fils, Plates: []projects.Plate{{Index: 1, Filaments: fils, TimeS: 600}}}
}

func codes(is []Issue) string {
	var s []string
	for _, i := range is {
		s = append(s, i.Code)
	}
	return strings.Join(s, ",")
}

func TestCheckOK(t *testing.T) {
	m := sliced("Bambu Lab H2S",
		projects.Filament{Slot: 1, Type: "PLA", Color: "#46A8F9", UsedG: 10},
		projects.Filament{Slot: 3, Type: "PLA", Color: "#DE4344", UsedG: 5})
	r := Check("cat.gcode.3mf", m, 0, h2s(), farm)
	if !r.OK || r.Plate != 1 {
		t.Fatalf("not ok: %+v", r.Problems)
	}
	if len(r.Mapping) != 3 || r.Mapping[0].Slot != 2 || r.Mapping[1] != nil || r.Mapping[2].Slot != 0 {
		t.Fatalf("mapping %+v", r.Mapping)
	}
}

func TestCheckProblems(t *testing.T) {
	st := h2s()
	st.Extruders[0].NozzleDiameter = 0.6
	m := sliced("Bambu Lab H2S",
		projects.Filament{Slot: 1, Type: "PETG", Color: "#46A8F9"},
		projects.Filament{Slot: 2, Type: "PLA", Color: "#00FF00"})
	r := Check("cat.gcode.3mf", m, 0, st, farm)
	if r.OK || codes(r.Problems) != "filament,filament,nozzle" {
		t.Fatalf("problems %s", codes(r.Problems))
	}
	r = Check("cat.gcode.3mf", sliced("Bambu Lab H2D"), 0, h2s(), farm)
	if codes(r.Problems) != "wrong_model" {
		t.Fatalf("model: %s", codes(r.Problems))
	}
	st = h2s()
	st.State = printer.StatePrinting
	if r = Check("cat.gcode.3mf", sliced("Bambu Lab H2S"), 0, st, farm); codes(r.Problems) != "busy" {
		t.Fatalf("busy: %s", codes(r.Problems))
	}
	if r = Check("cat.3mf", projects.Meta{PrinterModel: "Bambu Lab H2S"}, 0, h2s(), farm); codes(r.Problems) != "not_sliced" {
		t.Fatalf("not sliced: %s", codes(r.Problems))
	}
	two := sliced("Bambu Lab H2S")
	two.GcodePlates = []int{1, 2}
	if r = Check("cat.gcode.3mf", two, 0, h2s(), farm); codes(r.Problems) != "choose_plate" {
		t.Fatalf("plates: %s", codes(r.Problems))
	}
}

func TestCheckShadeAndLow(t *testing.T) {
	m := sliced("Bambu Lab H2S", projects.Filament{Slot: 1, Type: "PLA", Color: "#3C98F0", UsedG: 50})
	r := Check("cat.gcode.3mf", m, 0, h2s(), farm)
	if !r.OK || codes(r.Warnings) != "filament_shade,filament_low" {
		t.Fatalf("ok=%v warnings %s problems %s", r.OK, codes(r.Warnings), codes(r.Problems))
	}
}

func TestModelFromName(t *testing.T) {
	m := sliced("", projects.Filament{Slot: 1, Type: "PLA", Color: "#46A8F9"})
	r := Check("cat_H2S_v2.gcode.3mf", m, 0, h2s(), farm)
	if !r.OK || r.FileModel != "Bambu Lab H2S" || r.ModelFrom != "name" {
		t.Fatalf("%+v", r)
	}
	if got := projects.ModelFromName("box_k2plus.gcode", farm); got != "Creality K2 Plus" {
		t.Fatalf("k2: %q", got)
	}
	if got := projects.ModelFromName("box.gcode", farm); got != "" {
		t.Fatalf("none: %q", got)
	}
	r = Check("cat_h2d.gcode.3mf", sliced("Bambu Lab H2S"), 0, h2s(), farm)
	if !r.OK || codes(r.Warnings) != "name_model" {
		t.Fatalf("name warning: %s", codes(r.Warnings))
	}
}

func TestCheckCreality(t *testing.T) {
	st := printer.Status{ID: "k2", Brand: "creality", ProductName: "Creality K2 Plus", Online: true, State: printer.StateIdle,
		Extruders: []printer.Extruder{{NozzleDiameter: 0.4}},
		Trays: []printer.Tray{
			{Unit: 0, Slot: 0, Empty: true}, {Unit: 0, Slot: 1, Empty: true}, {Unit: 0, Slot: 2, Empty: true},
			{Unit: 0, Slot: 3, Type: "PLA", Color: "8A43FF"},
		}}
	m := projects.Meta{Sliced: true, PrinterModel: "Creality K2 Plus", Nozzle: 0.4,
		Filaments: []projects.Filament{{Slot: 1, Type: "PLA", Color: "#8A43FF", UsedG: 3}}}
	// Filament 1 of the file is found in slot 4: printable, tool 0 becomes T3.
	r := Check("box.gcode", m, 0, st, farm)
	if !r.OK || r.Mapping[0] == nil || r.Mapping[0].Slot != 3 {
		t.Fatalf("slot 4 holds it: %+v %+v", r.Problems, r.Mapping)
	}
	if tools := ToolMap(r.Mapping); tools[0] != 3 {
		t.Fatalf("tools = %v", tools)
	}
	m.Filaments[0].Color = "#FFFFFF"
	if r = Check("box.gcode", m, 0, st, farm); r.OK || codes(r.Problems) != "filament" {
		t.Fatalf("white is not loaded: %+v", r.Problems)
	}
	m.Filaments[0].Color = "#8A43FF"
	if r = Check("box.gcode.3mf", m, 0, st, farm); codes(r.Problems) != "format" {
		t.Fatalf("format: %s", codes(r.Problems))
	}
}

func TestColorDistance(t *testing.T) {
	cases := []struct {
		a, b     string
		min, max float64
	}{
		{"#FFFFFF", "#FFFFFF", 0, 0.01},
		{"#FFFFFF", "#DCDCDC", 5, 15},   // light grey spool for a white file: another shade
		{"#C2E189", "#C2E18A", 0, 5},    // rounding: same colour
		{"#46A8F9", "#DE4343", 40, 200}, // blue vs red: different
		{"#FFFFFF", "#46A8F9", 15, 200},
	}
	for _, c := range cases {
		if d := colorDistance(c.a, c.b); d < c.min || d > c.max {
			t.Errorf("%s vs %s = %.1f, want %.0f..%.0f", c.a, c.b, d, c.min, c.max)
		}
	}
}

// Colour rule "manual", nothing chosen yet: any loaded colour of the material; different colours of
// the file need different slots, the same colour shares one.
func TestCheckAnyColor(t *testing.T) {
	green := projects.Filament{Slot: 1, Type: "PLA", Color: "#00FF00", UsedG: 10}
	r := CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", green), 0, h2s(), farm, store.ColorsFile, nil, nil)
	if r.OK || codes(r.Problems) != "filament" {
		t.Fatalf("exact colours: %+v", r.Problems)
	}
	r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", green), 0, h2s(), farm, store.ColorsManual, nil, nil)
	if !r.OK || r.Filaments[0].Match != "any" || r.Mapping[0] == nil {
		t.Fatalf("any colour: %+v %+v", r.Problems, r.Filaments)
	}
	// Two colours of the file -> the two loaded PLA slots.
	white := projects.Filament{Slot: 2, Type: "PLA", Color: "#FFFFFF", UsedG: 1}
	r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", green, white), 0, h2s(), farm, store.ColorsManual, nil, nil)
	if !r.OK || r.Mapping[0].Slot == r.Mapping[1].Slot {
		t.Fatalf("two colours: %+v %+v", r.Problems, r.Mapping)
	}
	// Three colours, two PLA slots: refused.
	black := projects.Filament{Slot: 3, Type: "PLA", Color: "#000000", UsedG: 1}
	r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", green, white, black), 0, h2s(), farm, store.ColorsManual, nil, nil)
	if r.OK || codes(r.Problems) != "filament" {
		t.Fatalf("three colours: %+v", r.Problems)
	}
	// The same colour twice shares one slot.
	green2 := projects.Filament{Slot: 2, Type: "PLA", Color: "#00FF00", UsedG: 1}
	r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", green, green2), 0, h2s(), farm, store.ColorsManual, nil, nil)
	if !r.OK || r.Mapping[0].Slot != r.Mapping[1].Slot {
		t.Fatalf("same colour: %+v %+v", r.Problems, r.Mapping)
	}
	// No PETG loaded at all: a slot of another material is proposed (the
	// sender slices the project again with that material's preset).
	petg := projects.Filament{Slot: 1, Type: "PETG", Color: "#00FF00", UsedG: 1}
	r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", petg), 0, h2s(), farm, store.ColorsManual, nil, nil)
	if !r.OK || r.Filaments[0].Match != "material" || r.Filaments[0].TrayType != "PLA" {
		t.Fatalf("other material: %+v %+v", r.Problems, r.Filaments)
	}
	// The file rule never changes the material.
	if r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", petg), 0, h2s(), farm, store.ColorsFile, nil, nil); r.OK {
		t.Fatal("PETG accepted under the file rule")
	}
	// PETG loaded but its slot feeds another colour of the file: no other material is taken.
	st := h2s()
	st.Trays[1] = printer.Tray{Unit: 0, Slot: 1, Type: "PETG", Color: "FFFFFF", RemainG: -1}
	petg2 := projects.Filament{Slot: 2, Type: "PETG", Color: "#000000", UsedG: 1}
	r = CheckColors("cat.gcode.3mf", sliced("Bambu Lab H2S", petg, petg2), 0, st, farm, store.ColorsManual, nil, nil)
	if r.OK || codes(r.Problems) != "filament" {
		t.Fatalf("PETG taken: %+v %+v", r.Problems, r.Filaments)
	}
}

// Two colours of the file never get two spools of one colour, linked in the
// printer or not, and a colour that is loaded keeps its own spool.
func TestCheckAlikeSpools(t *testing.T) {
	white := projects.Filament{Slot: 1, Type: "PLA", Color: "#FFFFFF", UsedG: 180}
	black := projects.Filament{Slot: 2, Type: "PLA", Color: "#000000", UsedG: 2}
	m := sliced("Bambu Lab H2S", white, black)
	check := func(slots map[int]printer.TrayRef, trays ...printer.Tray) Result {
		st := h2s()
		for i := range trays {
			trays[i].Slot, trays[i].Type, trays[i].RemainG = i, "PLA", -1
		}
		st.Trays = trays
		return CheckColors("x.gcode.3mf", m, 0, st, farm, store.ColorsManual, slots, nil)
	}
	for name, trays := range map[string][]printer.Tray{
		"linked": {{Color: "000000", Linked: 1}, {Color: "000000", Linked: 1}, {Color: "FF0000"}},
		"equal":  {{Color: "000000"}, {Color: "000000"}, {Color: "FF0000"}},
		"alike":  {{Color: "000000"}, {Color: "101010"}, {Color: "FF0000"}},
	} {
		r := check(nil, trays...)
		if !r.OK || r.Mapping[0].Slot != 2 || r.Mapping[1].Slot != 0 {
			t.Errorf("%s: %+v %+v", name, r.Problems, r.Filaments)
		}
	}
	// Only black loaded: nothing is proposed for white, a person may still choose.
	r := check(nil, printer.Tray{Color: "000000"}, printer.Tray{Color: "000000"})
	if r.OK || codes(r.Problems) != "filament" || r.Filaments[0].Match != "none" || r.Filaments[1].Match != "exact" {
		t.Errorf("only black: %+v %+v", r.Problems, r.Filaments)
	}
	r = check(map[int]printer.TrayRef{1: {Slot: 0}, 2: {Slot: 0}}, printer.Tray{Color: "000000"}, printer.Tray{Color: "000000"})
	if !r.OK || r.Merge[2] != 1 {
		t.Errorf("chosen: %+v %+v", r.Problems, r.Merge)
	}
	// Two near shades in the file may come from two near shades in the printer.
	m = sliced("Bambu Lab H2S", black, projects.Filament{Slot: 1, Type: "PLA", Color: "#101010", UsedG: 2})
	r = check(nil, printer.Tray{Color: "000000"}, printer.Tray{Color: "101010"})
	if !r.OK || r.Mapping[0].Slot != 1 || r.Mapping[1].Slot != 0 {
		t.Errorf("shades: %+v %+v", r.Problems, r.Filaments)
	}
}

// Colour rule "manual": the slots a person chose are used and checked.
func TestCheckChosenSlots(t *testing.T) {
	white := projects.Filament{Slot: 1, Type: "PLA", Color: "#FFFFFF", UsedG: 10}
	black := projects.Filament{Slot: 2, Type: "PLA", Color: "#000000", UsedG: 1}
	m := sliced("Bambu Lab H2S", white, black)
	red, blue, empty := printer.TrayRef{Unit: 0, Slot: 0}, printer.TrayRef{Unit: 0, Slot: 2}, printer.TrayRef{Unit: 0, Slot: 1}
	r := CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsManual, map[int]printer.TrayRef{1: blue, 2: red}, nil)
	if !r.OK || *r.Mapping[0] != blue || *r.Mapping[1] != red || r.Filaments[0].Match != "manual" {
		t.Fatalf("chosen %+v %+v", r.Problems, r.Mapping)
	}
	// Two colours of the file in one slot: printed as one filament.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsManual, map[int]printer.TrayRef{1: blue, 2: blue}, nil)
	if !r.OK || r.Merge[2] != 1 || len(r.Merge) != 1 || !strings.Contains(codes(r.Warnings), "merge") {
		t.Fatalf("same slot %+v %+v %v", r.Problems, r.Warnings, r.Merge)
	}
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsManual, map[int]printer.TrayRef{1: empty}, nil)
	if r.OK || codes(r.Problems) != "slot" {
		t.Fatalf("empty slot %+v", r.Problems)
	}
	// A chosen slot of another material: printed with that material.
	st := h2s()
	st.Trays[1] = printer.Tray{Unit: 0, Slot: 1, Type: "PETG", Color: "FFFFFF", RemainG: -1}
	r = CheckColors("x.gcode.3mf", m, 0, st, farm, store.ColorsManual, map[int]printer.TrayRef{1: empty, 2: red}, nil)
	if !r.OK || r.Filaments[0].Match != "material" || *r.Mapping[0] != empty {
		t.Fatalf("other material chosen %+v %+v", r.Problems, r.Filaments)
	}
	// The file rule ignores chosen slots.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsFile, map[int]printer.TrayRef{1: blue, 2: red}, nil)
	if r.OK {
		t.Fatal("file rule took chosen slots")
	}
}

// Colour rule "same": a filament without a fixed colour takes any loaded
// colour; a fixed one must be printed in its material and colour, and the
// farm proposes the slot that holds it.
func TestCheckSameColors(t *testing.T) {
	white := projects.Filament{Slot: 1, Type: "PLA", Color: "#FFFFFF", UsedG: 10}
	black := projects.Filament{Slot: 2, Type: "PLA", Color: "#000000", UsedG: 1}
	m := sliced("Bambu Lab H2S", white, black)
	red, blue := printer.TrayRef{Unit: 0, Slot: 0}, printer.TrayRef{Unit: 0, Slot: 2}
	// Nothing fixed yet: as "manual".
	r := CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsSame, nil, nil)
	if !r.OK || r.Mapping[0] == nil || r.Mapping[1] == nil {
		t.Fatalf("nothing fixed: %+v %+v", r.Problems, r.Mapping)
	}
	// Filament 1 fixed blue, 2 red: the farm proposes those slots.
	fixed := map[int]store.TaskColor{1: {Type: "PLA", Color: "#46A8F9"}, 2: {Type: "PLA", Color: "#DE4343"}}
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsSame, nil, fixed)
	if !r.OK || *r.Mapping[0] != blue || *r.Mapping[1] != red || r.Filaments[0].Color != "#46A8F9" {
		t.Fatalf("fixed proposed: %+v %+v %+v", r.Problems, r.Mapping, r.Filaments)
	}
	// A person swaps them: refused.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsSame, map[int]printer.TrayRef{1: red, 2: blue}, fixed)
	if r.OK || codes(r.Problems) != "same_colors,same_colors" {
		t.Fatalf("swapped: %+v", r.Problems)
	}
	// The fixed colour is not loaded: refused.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsSame, nil,
		map[int]store.TaskColor{1: {Type: "PLA", Color: "#00FF00"}})
	if r.OK || codes(r.Problems) != "same_colors" {
		t.Fatalf("not loaded: %+v", r.Problems)
	}
	// Another material fixed (the first print changed the material): a PLA slot is refused.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsSame, nil,
		map[int]store.TaskColor{1: {Type: "PETG", Color: "#46A8F9"}})
	if r.OK || codes(r.Problems) != "same_colors" {
		t.Fatalf("material: %+v", r.Problems)
	}
	// Fixed colours mean nothing under the other rules.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsManual, map[int]printer.TrayRef{1: red, 2: blue}, fixed)
	if !r.OK {
		t.Fatalf("manual with fixed: %+v", r.Problems)
	}
}

func TestLowFilament(t *testing.T) {
	st := h2s()
	// Two filaments of the file in one slot: 20 + 15 g from a 30 g spool.
	m := sliced("Bambu Lab H2S",
		projects.Filament{Slot: 1, Type: "PLA", Color: "#46A8F9", UsedG: 20},
		projects.Filament{Slot: 2, Type: "PLA", Color: "#46A8F9", UsedG: 15})
	r := Check("a.gcode.3mf", m, 0, st, farm)
	if codes(r.Warnings) != "merge,filament_low" || r.Merge[2] != 1 || !strings.Contains(r.Warnings[1].Text, "filaments 1, 2") || !r.OK {
		t.Fatalf("summed: ok=%v %v", r.OK, r.Warnings)
	}
	// Enough left: no warning.
	m = sliced("Bambu Lab H2S", projects.Filament{Slot: 1, Type: "PLA", Color: "#46A8F9", UsedG: 30})
	if r = Check("a.gcode.3mf", m, 0, st, farm); codes(r.Warnings) != "" {
		t.Fatalf("enough: %v", r.Warnings)
	}
	// An empty tagged spool (0 g) counts.
	st.Trays[2].RemainG = 0
	if r = Check("a.gcode.3mf", m, 0, st, farm); codes(r.Warnings) != "filament_low" {
		t.Fatalf("0 g: %v", r.Warnings)
	}
	// A spool without a tag: its amount is unknown, no warning.
	st.Trays[2].RFID = false
	if r = Check("a.gcode.3mf", m, 0, st, farm); codes(r.Warnings) != "" {
		t.Fatalf("no tag: %v", r.Warnings)
	}
}

func TestCheckPlate(t *testing.T) {
	m := sliced("Bambu Lab H2S", projects.Filament{Slot: 1, Type: "PLA", Color: "#46A8F9", UsedG: 10})
	m.BedType = "Supertack Plate"
	m.PlateTemps = map[string][]int{"supertack_plate": {45}, "textured_plate": {65}, "eng_plate": {0}}
	st := h2s()
	// Textured PEI on the printer: sliced again for it.
	r := Check("a.gcode.3mf", m, 0, st, farm)
	if !r.OK || codes(r.Warnings) != "plate_change" || r.SliceFor != "Textured PEI Plate" || r.BedType != "textured_plate" ||
		r.FilePlate != "supertack" || r.PrinterPlate != "textured_pei" {
		t.Fatalf("change: %+v", r)
	}
	// The same plate: nothing to do.
	st.Plate = &printer.PlateState{Type: "supertack"}
	if r = Check("a.gcode.3mf", m, 0, st, farm); !r.OK || r.SliceFor != "" || codes(r.Warnings) != "" || r.BedType != "supertack_plate" {
		t.Fatalf("same: %+v", r)
	}
	// A plate the filament cannot be printed on.
	st.Plate = &printer.PlateState{Type: "engineering"}
	if r = Check("a.gcode.3mf", m, 0, st, farm); r.OK || codes(r.Problems) != "plate_filament" {
		t.Fatalf("filament: %+v", r.Problems)
	}
	// A plate the slicer settings do not have.
	st.Plate = &printer.PlateState{Type: "cool"}
	if r = Check("a.gcode.3mf", m, 0, st, farm); r.OK || codes(r.Problems) != "plate_slicer" {
		t.Fatalf("slicer: %+v", r.Problems)
	}
	// Unknown: checked before the print by a printer that reads plates, set by hand on others.
	st.Plate = nil
	st.ReadsPlate = true
	if r = Check("a.gcode.3mf", m, 0, st, farm); !r.OK || codes(r.Warnings) != "plate_check" {
		t.Fatalf("unknown: %+v", r)
	}
	st.ReadsPlate = false
	if r = Check("a.gcode.3mf", m, 0, st, farm); r.OK || codes(r.Problems) != "plate_unknown" {
		t.Fatalf("unknown, no reader: %+v", r.Problems)
	}
}

func TestCheckDualNozzles(t *testing.T) {
	st := h2s()
	st.Extruders = []printer.Extruder{{ID: 0, Label: "R", NozzleDiameter: 0.4}, {ID: 1, Label: "L", NozzleDiameter: 0.6}}
	st.Trays[0].Extruder, st.Trays[2].Extruder = 0, 1
	m := sliced("Bambu Lab H2S", projects.Filament{Slot: 1, Type: "PLA", Color: "#DE4343", UsedG: 10})
	m.Nozzles = []float64{0.4, 0.4}
	// The red slot feeds the right nozzle (0.4): fine, the left one is not used.
	if r := Check("a.gcode.3mf", m, 0, st, farm); !r.OK {
		t.Fatalf("right nozzle: %+v", r.Problems)
	}
	// The blue slot feeds the left nozzle (0.6): refused.
	m = sliced("Bambu Lab H2S", projects.Filament{Slot: 1, Type: "PLA", Color: "#46A8F9", UsedG: 1})
	m.Nozzles = []float64{0.4, 0.4}
	if r := Check("a.gcode.3mf", m, 0, st, farm); r.OK || codes(r.Problems) != "nozzle" || !strings.Contains(r.Problems[0].Text, "left nozzle has 0.6") {
		t.Fatalf("left nozzle: %+v", r.Problems)
	}
}

// Colour rule "one": every filament from one spool of the material.
func TestCheckOneColour(t *testing.T) {
	white := projects.Filament{Slot: 1, Type: "PLA", Color: "#FFFFFF", UsedG: 10}
	black := projects.Filament{Slot: 2, Type: "PLA", Color: "#000000", UsedG: 1}
	m := sliced("Bambu Lab H2S", white, black)
	blue := printer.TrayRef{Unit: 0, Slot: 2}
	// The slot nearest to the colour used most (white): light blue before red.
	r := CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsOne, nil, nil)
	if !r.OK || *r.Mapping[0] != blue || *r.Mapping[1] != blue || r.Merge[2] != 1 {
		t.Fatalf("one colour %+v %+v %v", r.Problems, r.Mapping, r.Merge)
	}
	// A person's choice wins.
	red := printer.TrayRef{Unit: 0, Slot: 0}
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsOne, map[int]printer.TrayRef{1: red, 2: red}, nil)
	if !r.OK || *r.Mapping[0] != red || *r.Mapping[1] != red {
		t.Fatalf("chosen %+v %+v", r.Problems, r.Mapping)
	}
	// Another material cannot come from the same spool.
	petg := projects.Filament{Slot: 2, Type: "PETG", Color: "#000000", UsedG: 1}
	r = CheckColors("x.gcode.3mf", sliced("Bambu Lab H2S", white, petg), 0, h2s(), farm, store.ColorsOne, nil, nil)
	if r.OK || len(r.Merge) != 0 {
		t.Fatalf("other material %+v %v", r.Problems, r.Merge)
	}

	// The first plate fixed the colour (red), also through a filament this
	// plate does not use: every filament is proposed in red.
	for _, fixed := range []map[int]store.TaskColor{{1: {Type: "PLA", Color: "#DE4343"}}, {3: {Type: "PLA", Color: "#DE4343"}}} {
		r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsOne, nil, fixed)
		if !r.OK || *r.Mapping[0] != red || *r.Mapping[1] != red {
			t.Fatalf("fixed %v: %+v %+v", fixed, r.Problems, r.Mapping)
		}
	}
	fixedRed := map[int]store.TaskColor{1: {Type: "PLA", Color: "#DE4343"}}
	// Another colour chosen: refused, said once for the whole print.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsOne, map[int]printer.TrayRef{1: blue, 2: blue}, fixedRed)
	if r.OK || codes(r.Problems) != "same_colors" {
		t.Fatalf("other colour: %+v", r.Problems)
	}
	// The fixed colour is not loaded on the printer: refused.
	r = CheckColors("x.gcode.3mf", m, 0, h2s(), farm, store.ColorsOne, nil, map[int]store.TaskColor{2: {Type: "PLA", Color: "#00FF00"}})
	if r.OK || codes(r.Problems) != "same_colors" {
		t.Fatalf("not loaded: %+v", r.Problems)
	}
}

// The plate goes into the file name on the printer, once.
func TestRemoteName(t *testing.T) {
	p := &store.Project{Code: "P0020"}
	for _, c := range []struct {
		file  string
		plate int
		want  string
	}{
		{"BlueWinter 180mm_upper_a2l.gcode.3mf", 2, "P0020_bluewinter_180mm_upper_a2l_plate2.gcode.3mf"},
		{"slicer/x/180mm_upper_k2plus_plate3.gcode", 3, "P0020_180mm_upper_k2plus_plate3.gcode"},
		{"cat.gcode", 0, "P0020_cat.gcode"},
	} {
		if got := RemoteName(p, c.file, c.plate); got != c.want {
			t.Errorf("RemoteName(%q, %d) = %q, want %q", c.file, c.plate, got, c.want)
		}
	}
}

// White and clear: the file's white never takes the clear spool by itself, a
// task fixed to clear takes no other.
func TestCheckSeeThrough(t *testing.T) {
	st := h2s()
	st.Trays[0].Color = "FFFFFF80"
	st.Trays[2] = printer.Tray{Unit: 0, Slot: 2, Type: "PLA", Color: "FFFFFF", RemainG: -1}
	m := sliced("Bambu Lab H2S", projects.Filament{Slot: 1, Type: "PLA", Color: "#FFFFFF", UsedG: 5})
	r := Check("cat.gcode.3mf", m, 0, st, farm)
	if !r.OK || r.Mapping[0].Slot != 2 {
		t.Errorf("white: %+v %+v", r.Problems, r.Mapping)
	}
	st.Trays[2].Empty = true
	if r = Check("cat.gcode.3mf", m, 0, st, farm); r.OK || !strings.Contains(r.Problems[0].Text, "PLA #FFFFFF transparent") {
		t.Errorf("only clear is loaded: %+v", r.Problems)
	}
	fixed := map[int]store.TaskColor{1: {Type: "PLA", Color: "#FFFFFF80"}}
	if r = CheckColors("cat.gcode.3mf", m, 0, st, farm, store.ColorsSame, nil, fixed); !r.OK {
		t.Errorf("a clear task: %+v", r.Problems)
	}
	st.Trays[0].Color = "FFFFFF"
	if r = CheckColors("cat.gcode.3mf", m, 0, st, farm, store.ColorsSame, nil, fixed); r.OK {
		t.Error("a clear task must not go on in white")
	}
}
