package moonraker

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func load(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile("testdata/k2plus_idle.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestK2PlusIdleWithCFS(t *testing.T) {
	st := printer.NewStatus(printer.Config{ID: "k2"})
	applyStatus(load(t), &st)

	if st.State != printer.StateIdle || st.RawState != "standby" {
		t.Errorf("state = %s / %s", st.State, st.RawState)
	}
	if len(st.Extruders) != 1 || st.Extruders[0].NozzleDiameter != 0.4 {
		t.Errorf("extruders = %+v", st.Extruders)
	}
	if len(st.AMS) != 1 {
		t.Fatalf("cfs units = %+v", st.AMS)
	}
	u := st.AMS[0]
	if u.Name != "CFS" || u.Serial != "TESTCFSSERIAL" || u.Humidity <= 0 {
		t.Errorf("cfs unit = %+v", u)
	}
	// 4 CFS slots + external rack
	if len(st.Trays) != 5 {
		t.Fatalf("trays = %d", len(st.Trays))
	}
	d := st.Trays[3]
	if d.Empty || d.Type != "PLA" || d.Color != "8A43FF" || d.RFID || d.ProfileID != "001001" {
		t.Errorf("slot D = %+v", d)
	}
	for i := 0; i < 3; i++ {
		if !st.Trays[i].Empty {
			t.Errorf("slot %d should be empty: %+v", i, st.Trays[i])
		}
	}
	if ext := st.Trays[4]; ext.Unit != -1 || !ext.Empty {
		t.Errorf("external rack = %+v", ext)
	}
}

func TestPrintingProgressAndRemaining(t *testing.T) {
	doc := load(t)
	merge(doc, map[string]any{
		"print_stats":    map[string]any{"state": "printing", "filename": "parts/bracket.gcode", "print_duration": 600.0, "info": map[string]any{"current_layer": 12.0, "total_layer": 120.0}},
		"display_status": map[string]any{"progress": 0.25},
	})
	st := printer.NewStatus(printer.Config{ID: "k2"})
	applyStatus(doc, &st)
	if st.State != printer.StatePrinting || st.Job != "bracket" {
		t.Errorf("state/job = %s %q", st.State, st.Job)
	}
	if st.Progress != 25 || st.ProgressExact != 25 || !st.ProgressNative {
		t.Errorf("progress = %d %v %v", st.Progress, st.ProgressExact, st.ProgressNative)
	}
	if st.Layer != 12 || st.TotalLayers != 120 {
		t.Errorf("layers = %d/%d", st.Layer, st.TotalLayers)
	}
	// 600 s for 25% -> 1800 s left = 30 min
	if st.RemainingMin != 30 {
		t.Errorf("remaining = %d", st.RemainingMin)
	}
}

func TestKlippyShutdown(t *testing.T) {
	doc := load(t)
	merge(doc, map[string]any{"webhooks": map[string]any{"state": "shutdown", "state_message": "MCU shutdown"}})
	st := printer.NewStatus(printer.Config{ID: "k2"})
	applyStatus(doc, &st)
	if st.State != printer.StateFailed || st.PrintError != "MCU shutdown" {
		t.Errorf("shutdown: %s %q", st.State, st.PrintError)
	}
}

func TestHelpers(t *testing.T) {
	if creColor("08a43ff") != "8A43FF" || creColor("ffffff") != "FFFFFF" || creColor("-1") != "" {
		t.Error("creColor")
	}
	if n, ok := productName("K2Plus-F6B5"); n != "Creality K2 Plus" || !ok {
		t.Errorf("productName = %q %v", n, ok)
	}
	if n, ok := productName("voron"); n != "voron" || ok {
		t.Errorf("productName generic = %q %v", n, ok)
	}
}

func TestCFSSpoolTakenOut(t *testing.T) {
	doc := map[string]any{"box": map[string]any{
		"T1": map[string]any{
			"state":         "connect",
			"type":          "CFS",
			"material_type": []any{"006002", "-1", "006002", "001001"},
			"color_value":   []any{"06c84ff", "-1", "0ff37af", "0ff1e1e"},
			"vender":        []any{"unknown", "none", "unknown", "none"},
		},
		"same_material": []any{
			[]any{"006002", "06c84ff", []any{"T1A"}, "PETG"},
			[]any{"006002", "0ff37af", []any{"T1C"}, "PETG"},
		},
	}}
	_, trays := parseCFS(doc)
	want := []bool{false, true, false, true} // D: the old spool's data, but no spool
	for i, w := range want {
		if trays[i].Empty != w {
			t.Errorf("slot %d empty=%v, want %v (%+v)", i, trays[i].Empty, w, trays[i])
		}
	}
	if trays[0].Type != "PETG" || trays[0].Color != "6C84FF" {
		t.Errorf("slot A %+v", trays[0])
	}
}

func TestCFSSpoolWithoutRFID(t *testing.T) {
	// Real K2 report: spools without Creality RFID put in empty slots A and C.
	doc := map[string]any{"box": map[string]any{
		"T1": map[string]any{
			"state":         "connect",
			"type":          "CFS",
			"material_type": []any{"-1", "-1", "-1", "-1"},
			"color_value":   []any{"-1", "-1", "-1", "-1"},
			"vender":        []any{"unknown", "none", "unknown", "none"},
		},
	}}
	_, trays := parseCFS(doc)
	for i, want := range []bool{true, false, true, false} {
		if trays[i].Unidentified != want || trays[i].Empty == want {
			t.Errorf("slot %d unidentified=%v empty=%v, want unidentified=%v", i, trays[i].Unidentified, trays[i].Empty, want)
		}
	}
}

func TestCFSActiveSlot(t *testing.T) {
	// Real K2 report while printing from slot D: "filament": "D".
	doc := map[string]any{"box": map[string]any{
		"T1": map[string]any{
			"state":         "connect",
			"type":          "CFS",
			"filament":      "D",
			"material_type": []any{"-1", "-1", "-1", "001001"},
			"color_value":   []any{"-1", "-1", "-1", "0000000"},
			"vender":        []any{"none", "none", "none", "unknown"},
		},
	}}
	_, trays := parseCFS(doc)
	for i, want := range []bool{false, false, false, true} {
		if trays[i].Active != want {
			t.Errorf("slot %d active=%v, want %v", i, trays[i].Active, want)
		}
	}
	doc["box"].(map[string]any)["T1"].(map[string]any)["filament"] = "None"
	_, trays = parseCFS(doc)
	for i, tr := range trays {
		if tr.Active {
			t.Errorf("slot %d active with no slot feeding", i)
		}
	}
}

// K2 auto refill: slots of one same_material entry are linked; a single slot
// is not; with auto refill off nothing is.
func TestCFSLinkedSpools(t *testing.T) {
	doc := map[string]any{"box": map[string]any{
		"auto_refill": 1.0,
		"T1": map[string]any{
			"state":         "connect",
			"type":          "CFS",
			"material_type": []any{"001001", "001001", "001001", "006002"},
			"color_value":   []any{"0ffffff", "0000000", "0ffffff", "0ff0000"},
			"vender":        []any{"unknown", "unknown", "unknown", "unknown"},
		},
		"same_material": []any{
			[]any{"001001", "0ffffff", []any{"T1A", "T1C"}, "PLA"},
			[]any{"001001", "0000000", []any{"T1B"}, "PLA"},
			[]any{"006002", "0ff0000", []any{"T1D"}, "PETG"},
		},
	}}
	_, trays := parseCFS(doc)
	for i, want := range []int{1, 0, 1, 0} {
		if trays[i].Linked != want {
			t.Errorf("slot %d linked=%d, want %d", i, trays[i].Linked, want)
		}
	}
	doc["box"].(map[string]any)["auto_refill"] = 0.0
	_, trays = parseCFS(doc)
	for i := range trays {
		if trays[i].Linked != 0 {
			t.Errorf("auto refill off, slot %d linked", i)
		}
	}
}

func TestCFSPrintSlots(t *testing.T) {
	trays := []printer.Tray{{Unit: 0, Slot: 0}, {Unit: 0, Slot: 1}, {Unit: 0, Slot: 2, Empty: true}, {Unit: 1, Slot: 0}, {Unit: -1}}
	got := printSlots(map[string]any{"T1A": "T1B", "T1B": "T1B", "T1C": "T1C", "T2A": "T2A", "T3A": "T3A"}, trays)
	if len(got) != 5 || got[0].Slot != 1 || got[1].Slot != 1 || got[2] != nil || got[3] != nil || got[4].Unit != 1 || got[4].Slot != 0 {
		t.Errorf("slots: %+v", got)
	}
}
