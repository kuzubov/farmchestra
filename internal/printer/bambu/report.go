package bambu

import (
	"fmt"
	"math/bits"
	"sort"
	"strconv"
	"strings"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// Bambu printers send partial JSON reports ("deltas"). The driver keeps one merged
// document per printer and rebuilds the normalized Status from it after every message.
//
// Field meanings below were verified on H2S, H2D (dual nozzle) and A2L (AMS Lite)
// raw reports; items marked "inferred" still need confirmation on more printers.

// replacedLists are arrays the printer always sends complete. They must replace the
// old value: an emptied AMS slot arrives as {"id":"0"} without filament fields, and
// merging it would keep the removed spool.
var replacedLists = map[string]bool{"ams": true, "tray": true, "vir_slot": true}

// merge deep-merges src into dst. Objects are merged recursively. Other arrays of
// objects that all carry an "id" (e.g. device.extruder.info) are merged element by
// element, because deltas may contain only the changed elements; any other value
// replaces the old one.
func merge(dst, src map[string]any) {
	for k, v := range src {
		switch sv := v.(type) {
		case map[string]any:
			dm, ok := dst[k].(map[string]any)
			if !ok {
				dm = map[string]any{}
				dst[k] = dm
			}
			merge(dm, sv)
		case []any:
			if da, ok := dst[k].([]any); ok && !replacedLists[k] && idList(sv) && idList(da) {
				dst[k] = mergeByID(da, sv)
			} else {
				dst[k] = v
			}
		default:
			dst[k] = v
		}
	}
}

func idList(a []any) bool {
	if len(a) == 0 {
		return false
	}
	for _, e := range a {
		m, ok := e.(map[string]any)
		if !ok {
			return false
		}
		if _, ok := m["id"]; !ok {
			return false
		}
	}
	return true
}

func mergeByID(dst, src []any) []any {
	index := map[string]int{}
	for i, e := range dst {
		index[fmt.Sprint(e.(map[string]any)["id"])] = i
	}
	for _, e := range src {
		sm := e.(map[string]any)
		key := fmt.Sprint(sm["id"])
		if i, ok := index[key]; ok {
			merge(dst[i].(map[string]any), sm)
		} else {
			nm := map[string]any{}
			merge(nm, sm)
			dst = append(dst, nm)
			index[key] = len(dst) - 1
		}
	}
	return dst
}

// applyReport fills the dynamic fields of st from the merged report document.
func applyReport(doc map[string]any, st *printer.Status) {
	applyVersion(doc, st)

	p := getMap(doc, "print")
	if p == nil {
		return
	}

	if s, ok := getStr(p, "gcode_state"); ok {
		st.RawState = s
		st.State = mapState(s)
	}
	// The printer's own calibration runs as a "system" print.
	printType, _ := getStr(p, "print_type")
	file, _ := getStr(p, "gcode_file")
	if st.State == printer.StatePrinting && (printType == "system" || strings.HasPrefix(file, "auto_cali")) {
		st.State = printer.StateCalibrating
	}
	st.Stage = ""
	if busy := st.State == printer.StatePrinting || st.State == printer.StateCalibrating ||
		st.State == printer.StatePreparing || st.State == printer.StatePaused; busy {
		st.Stage = stageText(getInt(p, "stg_cur", -1))
	}
	st.Progress = getInt(p, "mc_percent", 0)
	st.Layer = getInt(p, "layer_num", 0)
	st.TotalLayers = getInt(p, "total_layer_num", 0)
	st.RemainingMin = getInt(p, "mc_remaining_time", -1)
	if s, _ := getStr(p, "gcode_file"); s != "" {
		st.File = s
	}
	if s, _ := getStr(p, "subtask_name"); s != "" {
		st.Job = s
	} else if s, _ := getStr(p, "gcode_file"); s != "" {
		st.Job = s
	}
	if s, ok := getStr(p, "wifi_signal"); ok {
		st.WiFi = s
	}

	applyTemps(p, st)
	st.Extruders = parseExtruders(p)
	if _, ok := p["nozzle_temper"]; !ok && len(st.Extruders) > 0 {
		st.NozzleTemp, st.NozzleTarget = st.Extruders[0].Temp, st.Extruders[0].Target
	}

	if code := getInt(p, "print_error", 0); code != 0 {
		st.PrintError = fmt.Sprintf("%04X_%04X", uint32(code)>>16, uint32(code)&0xFFFF)
	} else {
		st.PrintError = ""
	}

	st.Errors = parseHMS(p)
	_, st.ErrorsKnown = p["hms"]
	st.Light = parseLight(p)
	st.StorageState = storageState(p)
	if _, ok := p["home_flag"]; ok {
		st.Homed = uint32(getInt(p, "home_flag", 0))&7 == 7 // bits 0-2: X, Y, Z homed
	}
	if plate := getMap(getMap(p, "device"), "plate"); plate != nil {
		st.PlateCode, _ = getStr(plate, "cur_id")
		st.ReadsPlate = true
	}
	switch v, _ := getStr(getMap(p, "ipcam"), "ipcam_record"); v {
	case "enable":
		st.Recording = "on"
	case "disable":
		st.Recording = "off"
	}
	st.AMS, st.Trays = parseAMS(p, versionModules(doc))
}

func mapState(s string) printer.State {
	switch strings.ToUpper(s) {
	case "IDLE":
		return printer.StateIdle
	case "PREPARE", "SLICING", "INIT":
		return printer.StatePreparing
	case "RUNNING":
		return printer.StatePrinting
	case "PAUSE":
		return printer.StatePaused
	case "FINISH":
		return printer.StateFinished
	case "FAILED":
		return printer.StateFailed
	}
	return printer.StateUnknown
}

// --- temperatures and extruders ---

func applyTemps(p map[string]any, st *printer.Status) {
	st.NozzleTemp = getFloat(p, "nozzle_temper", 0)
	st.NozzleTarget = getFloat(p, "nozzle_target_temper", 0)
	st.BedTemp = getFloat(p, "bed_temper", 0)
	st.BedTarget = getFloat(p, "bed_target_temper", 0)
	st.ChamberTemp = getFloat(p, "chamber_temper", 0)

	// The "device" block carries packed temperatures: low 16 bits = current,
	// high 16 bits = target. Used when the top-level fields are missing.
	dev := getMap(p, "device")
	if _, ok := p["bed_temper"]; !ok {
		if info := getMap(getMap(dev, "bed"), "info"); info != nil {
			st.BedTemp, st.BedTarget = unpackTemp(getInt(info, "temp", 0))
		}
	}
	if _, ok := p["chamber_temper"]; !ok {
		if info := getMap(getMap(dev, "ctc"), "info"); info != nil {
			st.ChamberTemp, _ = unpackTemp(getInt(info, "temp", 0))
		}
	}
}

func unpackTemp(v int) (cur, target float64) {
	return float64(v & 0xFFFF), float64((v >> 16) & 0xFFFF)
}

func parseExtruders(p map[string]any) []printer.Extruder {
	dev := getMap(p, "device")
	nozzles := map[int]map[string]any{}
	if list, ok := getMap(dev, "nozzle")["info"].([]any); ok {
		for _, n := range list {
			if m, ok := n.(map[string]any); ok {
				nozzles[getInt(m, "id", 0)] = m
			}
		}
	}

	out := []printer.Extruder{}
	if list, ok := getMap(dev, "extruder")["info"].([]any); ok && len(list) > 0 {
		for _, e := range list {
			m, ok := e.(map[string]any)
			if !ok {
				continue
			}
			ex := printer.Extruder{ID: getInt(m, "id", 0)}
			ex.Temp, ex.Target = unpackTemp(getInt(m, "temp", 0))
			if n := nozzles[ex.ID]; n != nil {
				ex.NozzleDiameter = getFloat(n, "diameter", 0)
				ex.NozzleType, _ = getStr(n, "type")
			}
			out = append(out, ex)
		}
	} else {
		// Older printers: a single extruder described by top-level fields.
		ex := printer.Extruder{
			Temp:           getFloat(p, "nozzle_temper", 0),
			Target:         getFloat(p, "nozzle_target_temper", 0),
			NozzleDiameter: getFloat(p, "nozzle_diameter", 0),
		}
		ex.NozzleType, _ = getStr(p, "nozzle_type")
		out = append(out, ex)
	}
	if len(out) == 2 {
		// H2D: extruder 0 is the right (main) nozzle, 1 the left one.
		for i := range out {
			if out[i].ID == 0 {
				out[i].Label = "R"
			} else {
				out[i].Label = "L"
			}
		}
	}
	return out
}

// storageState decodes the storage bits of home_flag (bits 8-9:
// 0 none, 1 normal, 2 abnormal, 3 read-only), falling back to the "sdcard" flag.
func storageState(p map[string]any) string {
	if _, ok := p["home_flag"]; ok {
		switch (uint32(getInt(p, "home_flag", 0)) >> 8) & 3 {
		case 0:
			return "none"
		case 1:
			return "ok"
		case 2:
			return "abnormal"
		case 3:
			return "readonly"
		}
	}
	if v, ok := p["sdcard"].(bool); ok {
		if v {
			return "ok"
		}
		return "none"
	}
	return ""
}

// parseLight: the chamber light is on when any chamber_light* node is on
// (H2 series have two: chamber_light and chamber_light2).
func parseLight(p map[string]any) string {
	list, _ := p["lights_report"].([]any)
	state := ""
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		node, _ := getStr(m, "node")
		if !strings.HasPrefix(node, "chamber_light") {
			continue
		}
		mode, _ := getStr(m, "mode")
		if mode == "on" {
			return "on"
		}
		state = "off"
	}
	return state
}

// lightNodes lists the chamber light nodes the printer reported.
func lightNodes(doc map[string]any) []string {
	list, _ := getMap(doc, "print")["lights_report"].([]any)
	var out []string
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			if node, _ := getStr(m, "node"); strings.HasPrefix(node, "chamber_light") {
				out = append(out, node)
			}
		}
	}
	return out
}

// --- HMS ---

func parseHMS(p map[string]any) []printer.HMSError {
	out := []printer.HMSError{}
	list, _ := p["hms"].([]any)
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		attr := uint32(getInt(m, "attr", 0))
		code := uint32(getInt(m, "code", 0))
		out = append(out, printer.HMSError{
			Code: fmt.Sprintf("%04X_%04X_%04X_%04X", attr>>16, attr&0xFFFF, code>>16, code&0xFFFF),
		})
	}
	return out
}

// --- AMS and trays ---

const (
	feedNone = 0xFFFF
	// External spool ids as used in vir_slot / vt_tray and in the high byte of feed codes.
	extIDMain   = 255 // H2 series: external spool of extruder 0
	extIDSecond = 254 // H2D: external spool of extruder 1; older printers: the only external spool
)

type slotRef struct{ unit, slot int }

func parseAMS(p map[string]any, modules map[string]module) ([]printer.AMSUnit, []printer.Tray) {
	units := []printer.AMSUnit{}
	trays := []printer.Tray{}
	active := activeSlots(p)

	amsRoot := getMap(p, "ams")
	exist, haveExist := existBits(amsRoot)
	reading, _ := hexBits(amsRoot, "tray_reading_bits")
	list, _ := amsRoot["ams"].([]any)
	for _, u := range list {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		unit := printer.AMSUnit{ID: getInt(um, "id", 0), Humidity: -1, Extruder: 0}
		unit.Temp = getFloat(um, "temp", 0)
		if h := getInt(um, "humidity_raw", 0); h > 0 {
			unit.Humidity = h
		}
		if info, ok := getStr(um, "info"); ok {
			// Hex bit field; bits 8..11 hold the extruder the unit is attached to.
			if v, err := strconv.ParseUint(info, 16, 32); err == nil {
				unit.Extruder = int(v>>8) & 0xF
			}
		}
		if m, ok := modules[strconv.Itoa(unit.ID)]; ok {
			unit.Name, unit.Serial, unit.Firmware = m.name, m.serial, m.firmware
		}
		units = append(units, unit)

		tl, _ := um["tray"].([]any)
		for _, t := range tl {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			tr := parseTray(tm, unit.ID)
			if bit, ok := existBit(unit.ID, tr.Slot); ok && haveExist {
				present := exist>>bit&1 == 1
				switch {
				case !present:
					// The sensor is the truth: an AMS keeps an old description
					// of an emptied slot.
					tr = printer.Tray{Unit: unit.ID, Slot: tr.Slot, Empty: true, RemainPct: -1, RemainG: -1, Extruder: -1}
				case tr.Empty:
					tr.Empty, tr.Unidentified = false, true
				}
				tr.Reading = present && reading>>bit&1 == 1
			}
			// Slot states seen on AMS 2 Pro: 1 = just put in, 5 = reading the
			// tag, 9 = filament in but unknown, 11 = known.
			if s := getInt(tm, "state", 0); !tr.Empty && (s == 1 || s == 5) {
				tr.Reading = true
			}
			tr.Extruder = unit.Extruder
			tr.Active = active[slotRef{unit.ID, tr.Slot}]
			trays = append(trays, tr)
		}
	}

	linkTrays(p, trays)

	// External spool holders: "vir_slot" list on H2 / A2 series, "vt_tray" on older models.
	if vl, ok := p["vir_slot"].([]any); ok {
		for i, t := range vl {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			vid := getInt(tm, "id", extIDMain)
			tr := parseTray(tm, -1)
			tr.Slot = i
			tr.ExtID = vid
			tr.Extruder = 0
			if len(vl) > 1 && vid == extIDSecond {
				tr.Extruder = 1 // inferred from H2D feed codes
			}
			tr.Active = active[slotRef{vid, 0}]
			trays = append(trays, tr)
		}
	} else if tm := getMap(p, "vt_tray"); tm != nil {
		tr := parseTray(tm, -1)
		tr.Slot = 0
		tr.ExtID = getInt(tm, "id", extIDSecond)
		tr.Extruder = 0
		tr.Active = active[slotRef{tr.ExtID, 0}]
		trays = append(trays, tr)
	}
	return units, trays
}

// existBits reads ams.tray_exist_bits: a hex bit field, one bit per AMS slot,
// set while the slot's sensor feels filament.
func existBits(ams map[string]any) (uint64, bool) { return hexBits(ams, "tray_exist_bits") }

// hexBits reads one of the AMS hex bit fields.
func hexBits(ams map[string]any, key string) (uint64, bool) {
	s, ok := getStr(ams, key)
	if !ok || s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 64)
	return v, err == nil
}

// existBit is the bit of a slot in tray_exist_bits. Only layouts seen on real
// printers are used: AMS units 0..3 (AMS, AMS 2 Pro) hold bits unit*4+slot,
// the AMS Lite of an A2L (unit 16) bits 24+slot. Other units fall back to the
// slot description.
func existBit(unit, slot int) (uint, bool) {
	if slot < 0 || slot > 3 {
		return 0, false
	}
	switch {
	case unit >= 0 && unit <= 3:
		return uint(unit*4 + slot), true
	case unit == 16:
		return uint(24 + slot), true
	}
	return 0, false
}

// linkTrays marks the spools the printer switches between by itself when one
// runs out: device.extruder.info[n].filam_bak lists one slot bit mask per
// group (bit = AMS unit * 4 + slot, as tray_exist_bits), per extruder. The
// printer recomputes the groups at once when a spool is taken out or put in.
func linkTrays(p map[string]any, trays []printer.Tray) {
	list, ok := getMap(getMap(p, "device"), "extruder")["info"].([]any)
	if !ok {
		return
	}
	exts := make([]map[string]any, 0, len(list))
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			exts = append(exts, m)
		}
	}
	sort.SliceStable(exts, func(i, j int) bool { return getInt(exts[i], "id", 0) < getInt(exts[j], "id", 0) })
	group := 0
	for _, m := range exts {
		masks, _ := m["filam_bak"].([]any)
		for _, v := range masks {
			f, ok := v.(float64)
			if !ok || f <= 0 {
				continue
			}
			mask := uint64(f)
			if bits.OnesCount64(mask) < 2 {
				continue
			}
			group++
			for i := range trays {
				if b, ok := existBit(trays[i].Unit, trays[i].Slot); ok && mask>>b&1 == 1 {
					trays[i].Linked = group
				}
			}
		}
	}
}

// activeSlots returns the slots currently feeding an extruder. External spools are
// keyed as {externalID, 0}.
func activeSlots(p map[string]any) map[slotRef]bool {
	out := map[slotRef]bool{}
	if list, ok := getMap(getMap(p, "device"), "extruder")["info"].([]any); ok && len(list) > 0 {
		for _, e := range list {
			m, ok := e.(map[string]any)
			if !ok {
				continue
			}
			// "snow" = slot now: high byte = AMS unit id (or external spool id), low byte = slot.
			code := getInt(m, "snow", feedNone)
			if code == feedNone || code < 0 {
				continue
			}
			unit, slot := code>>8, code&0xFF
			if slot == 0xFF {
				continue // H2D: 0xFEFF = the left nozzle has nothing fed
			}
			if unit == extIDMain || unit == extIDSecond {
				slot = 0
			}
			out[slotRef{unit, slot}] = true
		}
		return out
	}
	// Older printers: single global tray index (unit*4 + slot), 254/255 = external.
	now := getInt(getMap(p, "ams"), "tray_now", 255)
	switch {
	case now == extIDSecond:
		out[slotRef{extIDSecond, 0}] = true
	case now >= 0 && now < extIDSecond:
		out[slotRef{now / 4, now % 4}] = true
	}
	return out
}

func parseTray(m map[string]any, unit int) printer.Tray {
	tr := printer.Tray{Unit: unit, Slot: getInt(m, "id", 0), RemainPct: -1, RemainG: -1, Extruder: -1}
	typ, _ := getStr(m, "tray_type")
	if typ == "" {
		tr.Empty = true
		return tr
	}
	tr.Type = typ
	tr.Brand, _ = getStr(m, "tray_sub_brands")
	if c, _ := getStr(m, "tray_color"); len(c) >= 6 {
		tr.Color = colorlab.Code(c)
	}
	if cols, ok := m["cols"].([]any); ok && len(cols) > 1 {
		for _, c := range cols {
			if cs, ok := c.(string); ok && len(cs) >= 6 {
				tr.Colors = append(tr.Colors, colorlab.Code(cs))
			}
		}
	}
	tr.ProfileID, _ = getStr(m, "tray_info_idx")
	tr.ProductID, _ = getStr(m, "tray_id_name")
	tr.Diameter = getFloat(m, "tray_diameter", 0)
	tr.NozzleMin = getInt(m, "nozzle_temp_min", 0)
	tr.NozzleMax = getInt(m, "nozzle_temp_max", 0)
	tr.WeightG = getInt(m, "tray_weight", 0)

	if uid, _ := getStr(m, "tag_uid"); uid != "" && strings.Trim(uid, "0") != "" {
		tr.RFID = true
		tr.TagUID = uid
	}
	if u, _ := getStr(m, "tray_uuid"); strings.Trim(u, "0") != "" {
		tr.SpoolUUID = u
	}
	// The remaining amount is only measured for RFID spools. Without a tag the
	// printer reports -1 (H2 series) or a placeholder 100 (AMS Lite).
	if tr.RFID {
		tr.RemainPct = getInt(m, "remain", -1)
		tr.LengthM = getInt(m, "total_len", 0) / 1000
		if tr.RemainPct >= 0 && tr.WeightG > 0 {
			tr.RemainG = tr.WeightG * tr.RemainPct / 100
		}
	}
	return tr
}

// --- get_version ---

type module struct{ name, serial, firmware string }

// versionModules returns AMS modules from a get_version reply keyed by AMS unit id.
// Module names look like "n3f/0" (AMS 2 Pro), "ams_f1/16" (AMS Lite).
func versionModules(doc map[string]any) map[string]module {
	out := map[string]module{}
	list, _ := getMap(doc, "info")["module"].([]any)
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		name, _ := getStr(m, "name")
		i := strings.LastIndex(name, "/")
		if i < 0 {
			continue
		}
		pn, _ := getStr(m, "product_name")
		sn, _ := getStr(m, "sn")
		fw, _ := getStr(m, "sw_ver")
		out[name[i+1:]] = module{name: cleanProductName(pn), serial: sn, firmware: fw}
	}
	return out
}

// applyVersion fills product name and firmware from the "ota" module.
func applyVersion(doc map[string]any, st *printer.Status) {
	list, _ := getMap(doc, "info")["module"].([]any)
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := getStr(m, "name"); name == "ota" {
			st.ProductName, _ = getStr(m, "product_name")
			st.Firmware, _ = getStr(m, "sw_ver")
		}
	}
}

// cleanProductName turns "AMS 2 Pro (1)" into "AMS 2 Pro".
func cleanProductName(s string) string {
	if i := strings.LastIndex(s, " ("); i > 0 && strings.HasSuffix(s, ")") {
		return s[:i]
	}
	return s
}

// --- loose JSON helpers: Bambu mixes numbers and numeric strings freely ---

func getMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	return v
}

func getStr(m map[string]any, key string) (string, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", false
	}
	switch t := v.(type) {
	case string:
		return t, true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	}
	return fmt.Sprint(v), true
}

func getFloat(m map[string]any, key string, def float64) float64 {
	switch t := m[key].(type) {
	case float64:
		return t
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f
		}
	}
	return def
}

func getInt(m map[string]any, key string, def int) int {
	switch t := m[key].(type) {
	case float64:
		return int(t)
	case string:
		if i, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return int(i)
		}
	}
	return def
}

// stages are Bambu's stg_cur values (as listed by ha-bambulab); 0 (printing)
// and 255 (idle) say nothing more than the state.
var stages = map[int]string{
	1: "Auto bed leveling", 2: "Heatbed preheating", 3: "Vibration compensation", 4: "Changing filament",
	5: "Paused (M400)", 6: "Paused: filament runout", 7: "Heating hotend", 8: "Calibrating extrusion",
	9: "Scanning bed surface", 10: "Inspecting first layer", 11: "Identifying build plate type",
	12: "Calibrating micro lidar", 13: "Homing toolhead", 14: "Cleaning nozzle tip",
	15: "Checking extruder temperature", 16: "Paused by the user", 17: "Paused: front cover falling",
	18: "Calibrating micro lidar", 19: "Calibrating extrusion flow", 20: "Paused: nozzle temperature malfunction",
	21: "Paused: heatbed temperature malfunction", 22: "Unloading filament", 23: "Paused: skipped step",
	24: "Loading filament", 25: "Calibrating motor noise", 26: "Paused: AMS lost",
	27: "Paused: heat break fan too slow", 28: "Paused: chamber temperature control error", 29: "Cooling chamber",
	30: "Paused by G-code", 31: "Motor noise showoff", 32: "Paused: nozzle filament covered",
	33: "Paused: cutter error", 34: "Paused: first layer error", 35: "Paused: nozzle clog",
}

func stageText(n int) string { return stages[n] }
