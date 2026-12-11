package bambu

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func loadDoc(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestApplyReportFull(t *testing.T) {
	doc := loadDoc(t, "testdata/pushall_p1.json")
	st := printer.NewStatus(printer.Config{ID: "p1"})
	applyReport(doc, &st)

	if st.State != printer.StatePrinting || st.RawState != "RUNNING" {
		t.Errorf("state = %s/%s", st.State, st.RawState)
	}
	if st.Progress != 42 || st.Layer != 120 || st.TotalLayers != 300 || st.RemainingMin != 75 {
		t.Errorf("progress fields: %+v", st)
	}
	if st.Job != "bracket_x4" {
		t.Errorf("job = %q", st.Job)
	}
	if st.NozzleTemp != 219.8 || st.BedTarget != 55 || st.ChamberTemp != 31 {
		t.Errorf("temps: %v %v %v", st.NozzleTemp, st.BedTarget, st.ChamberTemp)
	}
	if len(st.Errors) != 1 || st.Errors[0].Code != "0300_0100_0001_0007" {
		t.Errorf("hms = %+v", st.Errors)
	}
	if st.PrintError != "" {
		t.Errorf("print error = %q", st.PrintError)
	}

	if len(st.Trays) != 5 {
		t.Fatalf("trays = %d, want 5", len(st.Trays))
	}
	a1, a2, a3, a4, ext := st.Trays[0], st.Trays[1], st.Trays[2], st.Trays[3], st.Trays[4]
	if a1.Type != "PLA" || a1.Color != "FFFFFF" || a1.RemainPct != 80 || !a1.RFID || a1.Active {
		t.Errorf("A1 = %+v", a1)
	}
	if a2.Type != "PETG" || a2.RFID || a2.RemainPct != -1 || a2.RemainG != -1 || !a2.Active {
		t.Errorf("A2 = %+v", a2)
	}
	if !a3.Empty {
		t.Errorf("A3 should be empty: %+v", a3)
	}
	if a4.RemainPct != 15 || !a4.RFID {
		t.Errorf("A4 remain from string = %d", a4.RemainPct)
	}
	if ext.Unit != -1 || ext.Type != "TPU" || ext.Active {
		t.Errorf("ext = %+v", ext)
	}
}

func TestMergeDelta(t *testing.T) {
	doc := loadDoc(t, "testdata/pushall_p1.json")
	delta := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"mc_percent":43,"gcode_state":"PAUSE","ams":{"tray_now":"3"},"print_error":50348044}}`), &delta)
	merge(doc, delta)

	st := printer.NewStatus(printer.Config{ID: "p1"})
	applyReport(doc, &st)
	if st.Progress != 43 || st.State != printer.StatePaused {
		t.Errorf("after delta: progress=%d state=%s", st.Progress, st.State)
	}
	if st.Layer != 120 || st.Job != "bracket_x4" {
		t.Errorf("delta must keep untouched fields: layer=%d job=%q", st.Layer, st.Job)
	}
	if len(st.Trays) != 5 || !st.Trays[3].Active || st.Trays[1].Active {
		t.Errorf("tray_now delta not applied: %+v", st.Trays)
	}
	if st.PrintError != "0300_400C" {
		t.Errorf("print error = %q", st.PrintError)
	}
}

func TestPackedTempsH2(t *testing.T) {
	doc := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"gcode_state":"IDLE","device":{
		"extruder":{"state":0,"info":[{"id":0,"temp":14418140},{"id":1,"temp":25}]},
		"bed":{"info":{"temp":3604535}},
		"ctc":{"info":{"temp":30}}}}}`), &doc)
	st := printer.NewStatus(printer.Config{ID: "h2d"})
	applyReport(doc, &st)
	// 14418140 = 220<<16 | 220 ; 3604535 = 55<<16 | 55
	if st.NozzleTemp != 220 || st.NozzleTarget != 220 || st.BedTemp != 55 || st.BedTarget != 55 || st.ChamberTemp != 30 {
		t.Errorf("packed temps: %+v", st)
	}
	if st.State != printer.StateIdle {
		t.Errorf("state = %s", st.State)
	}
}

func TestH2DDualExtruder(t *testing.T) {
	st := printer.NewStatus(printer.Config{ID: "h2d"})
	applyReport(loadDoc(t, "testdata/h2d_dual.json"), &st)

	if st.ProductName != "Bambu Lab H2D" || st.Firmware != "01.02.04.00" {
		t.Errorf("version: %q %q", st.ProductName, st.Firmware)
	}
	if len(st.Extruders) != 2 {
		t.Fatalf("extruders = %+v", st.Extruders)
	}
	r, l := st.Extruders[0], st.Extruders[1]
	if r.Label != "R" || r.Temp != 220 || r.Target != 220 || r.NozzleType != "HS01" {
		t.Errorf("right extruder = %+v", r)
	}
	if l.Label != "L" || l.Temp != 19 || l.Target != 0 || l.NozzleDiameter != 0.6 {
		t.Errorf("left extruder = %+v", l)
	}
	if st.ChamberTemp != 20 {
		t.Errorf("chamber from device block = %v", st.ChamberTemp)
	}

	if len(st.AMS) != 1 {
		t.Fatalf("ams = %+v", st.AMS)
	}
	u := st.AMS[0]
	if u.Name != "AMS 2 Pro" || u.Serial != "TESTAMS0" || u.Extruder != 0 || u.Humidity != 53 {
		t.Errorf("ams unit = %+v", u)
	}

	// 4 AMS slots + 2 external holders
	if len(st.Trays) != 6 {
		t.Fatalf("trays = %d", len(st.Trays))
	}
	extL, extR := st.Trays[4], st.Trays[5]
	// The left nozzle reports 0xFEFF: a spool on the holder, but nothing fed.
	if extL.Type != "PETG" || extL.Extruder != 1 || extL.Active {
		t.Errorf("left external spool = %+v", extL)
	}
	if !extR.Empty || extR.Extruder != 0 || extR.Active {
		t.Errorf("right external spool = %+v", extR)
	}
	a1 := st.Trays[0]
	if a1.RemainG != 100 || a1.WeightG != 1000 || a1.LengthM != 330 || a1.ProfileID != "GFA01" || a1.SpoolUUID != "0123456789ABCDEF0123456789ABCDEF" {
		t.Errorf("RFID spool details = %+v", a1)
	}
	if st.Trays[0].Active || st.Trays[0].Extruder != 0 {
		t.Errorf("AMS slot 1 = %+v", st.Trays[0])
	}
}

func TestA2LAMSLite(t *testing.T) {
	st := printer.NewStatus(printer.Config{ID: "a2l"})
	applyReport(loadDoc(t, "testdata/a2l_ams_lite.json"), &st)

	if len(st.AMS) != 1 || st.AMS[0].ID != 16 || st.AMS[0].Name != "AMS Lite" || st.AMS[0].Humidity != -1 {
		t.Errorf("ams = %+v", st.AMS)
	}
	if len(st.Extruders) != 1 || st.Extruders[0].Label != "" || st.Extruders[0].NozzleType != "HA00" {
		t.Errorf("extruders = %+v", st.Extruders)
	}
	if st.Trays[0].RemainPct != -1 {
		t.Errorf("AMS Lite placeholder remain must be unknown without RFID: %d", st.Trays[0].RemainPct)
	}
	// snow 4096 = 0x1000 -> unit 16, slot 0
	if !st.Trays[0].Active || st.Trays[0].Unit != 16 || st.Trays[1].Active {
		t.Errorf("active tray: %+v", st.Trays[:2])
	}
}

func TestMergeArraysByID(t *testing.T) {
	doc := loadDoc(t, "testdata/h2d_dual.json")
	delta := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"device":{"extruder":{"info":[{"id":1,"temp":3604535}]}}}}`), &delta)
	merge(doc, delta)

	st := printer.NewStatus(printer.Config{ID: "h2d"})
	applyReport(doc, &st)
	if len(st.Extruders) != 2 || st.Extruders[0].Temp != 220 || st.Extruders[1].Temp != 55 {
		t.Errorf("partial array delta must keep other elements: %+v", st.Extruders)
	}
}

func TestSpoolRemovedClearsSlot(t *testing.T) {
	doc := loadDoc(t, "testdata/a2l_ams_lite.json")
	// Real A2L report after the spool was removed: trays carry only their id.
	delta := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"ams":{"tray_exist_bits":"0","ams":[{"id":"16","info":"1005",
		"tray":[{"id":"0"},{"id":"1"},{"id":"2"},{"id":"3"}]}]}}}`), &delta)
	merge(doc, delta)

	st := printer.NewStatus(printer.Config{ID: "a2l"})
	applyReport(doc, &st)
	if len(st.AMS) != 1 || st.AMS[0].Name != "AMS Lite" {
		t.Errorf("ams unit lost: %+v", st.AMS)
	}
	for _, tr := range st.Trays[:4] {
		if !tr.Empty {
			t.Errorf("removed spool still shown: %+v", tr)
		}
	}
}

func TestParseNotify(t *testing.T) {
	msg := "NOTIFY * HTTP/1.1\r\nHost: 239.255.255.250:1990\r\nLocation: 192.168.1.10\r\n" +
		"NT: urn:bambulab-com:device:3dprinter:1\r\nUSN: TESTSERIAL\r\nDevModel.bambu.com: O1D\r\n" +
		"DevName.bambu.com: 3DP-094-194\r\nDevConnect.bambu.com: lan\r\nDevVersion.bambu.com: 01.02.04.00\r\n\r\n"
	a, ok := parseNotify([]byte(msg))
	if !ok || a.Serial != "TESTSERIAL" || a.IP != "192.168.1.10" || a.ModelCode != "O1D" || a.Connect != "lan" {
		t.Errorf("parseNotify = %+v, %v", a, ok)
	}
	if _, ok := parseNotify([]byte("M-SEARCH * HTTP/1.1\r\n\r\n")); ok {
		t.Error("non-NOTIFY accepted")
	}
}

func TestH2DIdleLeftNozzleFeedsNothing(t *testing.T) {
	doc := loadDoc(t, "testdata/h2d_dual.json")
	// Real H2D report: the right nozzle prints from AMS slot 2, the left one
	// reports 0xFEFF (external holder 254, slot 255) = nothing fed.
	delta := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"device":{"extruder":{"info":[{"id":0,"snow":1},{"id":1,"snow":65279}]}}}}`), &delta)
	merge(doc, delta)

	st := printer.NewStatus(printer.Config{ID: "h2d"})
	applyReport(doc, &st)
	for _, tr := range st.Trays {
		if tr.Unit < 0 && tr.Active {
			t.Errorf("external spool must not be active: %+v", tr)
		}
		if tr.Unit == 0 && tr.Slot == 1 && !tr.Active {
			t.Errorf("AMS slot 2 must be active: %+v", tr)
		}
	}
}

func TestPlateAndHome(t *testing.T) {
	var st printer.Status
	doc := map[string]any{"print": map[string]any{"home_flag": float64(-1066969704),
		"device": map[string]any{"plate": map[string]any{"base": float64(1), "cur_id": "", "mat": float64(1)}}}}
	applyReport(doc, &st)
	if st.Homed || st.PlateCode != "" || !st.ReadsPlate {
		t.Fatalf("after start: homed=%v code=%q reads=%v", st.Homed, st.PlateCode, st.ReadsPlate)
	}
	merge(doc, map[string]any{"print": map[string]any{"home_flag": float64(-1066969697),
		"device": map[string]any{"plate": map[string]any{"base": float64(9), "cur_id": "P0301"}}}})
	applyReport(doc, &st)
	if !st.Homed || st.PlateCode != "P0301" {
		t.Fatalf("after read: homed=%v code=%q", st.Homed, st.PlateCode)
	}
	var a2l printer.Status
	applyReport(map[string]any{"print": map[string]any{"home_flag": float64(7)}}, &a2l)
	if a2l.ReadsPlate {
		t.Fatal("A2L does not read plates")
	}
}

func TestExistBits(t *testing.T) {
	// Real H2S report: A1 known, A2 filament sensed but its description lost
	// (state 9), A3 shows a stale description while the sensor is empty.
	doc := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"ams":{"tray_exist_bits":"3","ams":[{"id":"0","info":"1003","tray":[
		{"id":"0","state":11,"tray_type":"PLA","tray_color":"FFFFFFFF","tray_info_idx":"GFA01","tag_uid":"0000000000000000"},
		{"id":"1","state":9},
		{"id":"2","state":3,"tray_type":"PLA","tray_color":"56B7E6FF","tray_info_idx":"GFA01"},
		{"id":"3","state":0}]}]}}}`), &doc)
	st := printer.NewStatus(printer.Config{ID: "h2s"})
	applyReport(doc, &st)
	tr := st.Trays
	if tr[0].Empty || tr[0].Unidentified || tr[0].Type != "PLA" {
		t.Errorf("A1 = %+v", tr[0])
	}
	if tr[1].Empty || !tr[1].Unidentified || tr[1].Type != "" {
		t.Errorf("A2 sensed without description must be unidentified, not empty: %+v", tr[1])
	}
	if !tr[2].Empty || tr[2].Type != "" {
		t.Errorf("A3 empty sensor must win over a stale description: %+v", tr[2])
	}
	if !tr[3].Empty || tr[3].Unidentified {
		t.Errorf("A4 = %+v", tr[3])
	}

	// AMS Lite (unit 16) uses bits 24+slot: 0x5000000 = slots 0 and 2.
	doc = map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"ams":{"tray_exist_bits":"5000000","ams":[{"id":"16","info":"1005","tray":[
		{"id":"0","tray_type":"PLA","tray_color":"C2E189FF","tag_uid":"B225662B00000100"},
		{"id":"1"},{"id":"2"},{"id":"3"}]}]}}}`), &doc)
	st = printer.NewStatus(printer.Config{ID: "a2l"})
	applyReport(doc, &st)
	tr = st.Trays
	if tr[0].Empty || !tr[0].RFID || !tr[1].Empty || tr[2].Empty || !tr[2].Unidentified || !tr[3].Empty {
		t.Errorf("AMS Lite slots = %+v", tr[:4])
	}
}

// Linked spools as the H2D reported them (2026-12-04): slots 1+2+3 of AMS A
// in one group; a second group of two on the same extruder; a "group" of one
// slot is no link.
func TestLinkedSpools(t *testing.T) {
	doc := loadDoc(t, "testdata/h2d_dual.json")
	delta := map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"device":{"extruder":{"info":[{"id":0,"filam_bak":[3,12]},{"id":1,"filam_bak":[4]}]}}}}`), &delta)
	merge(doc, delta)
	st := printer.NewStatus(printer.Config{ID: "h2d"})
	applyReport(doc, &st)
	want := map[[2]int]int{{0, 0}: 1, {0, 1}: 1, {0, 2}: 2, {0, 3}: 2}
	for _, tr := range st.Trays {
		if tr.Unit != 0 {
			continue
		}
		if tr.Linked != want[[2]int{tr.Unit, tr.Slot}] {
			t.Errorf("slot %d linked=%d, want %d", tr.Slot, tr.Linked, want[[2]int{tr.Unit, tr.Slot}])
		}
	}

	// The printer drops an emptied slot from the group: no link left.
	delta = map[string]any{}
	_ = json.Unmarshal([]byte(`{"print":{"device":{"extruder":{"info":[{"id":0,"filam_bak":[]},{"id":1,"filam_bak":[]}]}}}}`), &delta)
	merge(doc, delta)
	st = printer.NewStatus(printer.Config{ID: "h2d"})
	applyReport(doc, &st)
	for _, tr := range st.Trays {
		if tr.Linked != 0 {
			t.Errorf("stale link: %+v", tr)
		}
	}
}
