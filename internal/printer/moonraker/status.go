package moonraker

import (
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Klipper objects we subscribe to when the printer has them.
var wantedObjects = []string{
	"webhooks",
	"print_stats",
	"display_status",
	"virtual_sdcard",
	"idle_timeout",
	"extruder",
	"heater_bed",
	"temperature_sensor chamber_temp",
	"heater_generic chamber_heater",
	// Creality chamber light.
	"output_pin LED",
	// Creality CFS (filament system) and external spool holder.
	"box",
	"filament_rack",
}

// merge deep-merges src into dst; Moonraker sends only the changed fields.
func merge(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			dm, ok := dst[k].(map[string]any)
			if !ok {
				dm = map[string]any{}
				dst[k] = dm
			}
			merge(dm, sm)
			continue
		}
		dst[k] = v
	}
}

// applyStatus fills st from the merged Klipper object status.
func applyStatus(doc map[string]any, st *printer.Status) {
	ps := getMap(doc, "print_stats")
	state := getStr(ps, "state")
	st.RawState = state
	switch state {
	case "standby":
		st.State = printer.StateIdle
	case "printing":
		st.State = printer.StatePrinting
	case "paused":
		st.State = printer.StatePaused
	case "complete":
		st.State = printer.StateFinished
	case "cancelled", "error":
		st.State = printer.StateFailed
	default:
		st.State = printer.StateUnknown
	}
	if state == "error" {
		st.PrintError = getStr(ps, "message")
	}
	// Klipper itself not ready (shutdown, MCU error, starting up).
	if wh := getMap(doc, "webhooks"); wh != nil {
		if ws := getStr(wh, "state"); ws != "" && ws != "ready" {
			st.RawState = "klippy_" + ws
			if ws == "startup" {
				st.State = printer.StatePreparing
			} else {
				st.State = printer.StateFailed
				st.PrintError = getStr(wh, "state_message")
			}
		}
	}

	if f := getStr(ps, "filename"); f != "" {
		st.File = "/" + strings.TrimPrefix(f, "/")
		st.Job = strings.TrimSuffix(path.Base(f), ".gcode")
	}

	// Progress: Klipper reports a fraction (file position based).
	vs := getMap(doc, "virtual_sdcard")
	prog := getFloat(getMap(doc, "display_status"), "progress", 0)
	if prog == 0 {
		prog = getFloat(vs, "progress", 0)
	}
	if st.State == printer.StateFinished {
		prog = 1
	}
	prog = math.Max(0, math.Min(prog, 1))
	st.ProgressExact = prog * 100
	st.Progress = int(st.ProgressExact)
	st.ProgressNative = true

	info := getMap(ps, "info")
	st.Layer = getInt(info, "current_layer", 0)
	st.TotalLayers = getInt(info, "total_layer", 0)
	if st.TotalLayers == 0 {
		st.Layer = getInt(vs, "layer", 0)
		st.TotalLayers = getInt(vs, "layer_count", 0)
	}

	st.PrintTimeS = int(getFloat(ps, "print_duration", 0))
	st.ElapsedS = int(getFloat(ps, "total_duration", 0))
	st.FilamentUsedMM = getFloat(ps, "filament_used", 0)

	// Remaining time is not reported; estimate it from print time and progress.
	st.RemainingMin = -1
	if (st.State == printer.StatePrinting || st.State == printer.StatePaused) && prog > 0.01 {
		elapsed := getFloat(ps, "print_duration", 0)
		if elapsed > 0 {
			st.RemainingMin = int(math.Round(elapsed / prog * (1 - prog) / 60))
		}
	}

	ex := getMap(doc, "extruder")
	st.NozzleTemp = getFloat(ex, "temperature", 0)
	st.NozzleTarget = getFloat(ex, "target", 0)
	st.Extruders = []printer.Extruder{{
		ID: 0, Temp: st.NozzleTemp, Target: st.NozzleTarget,
		NozzleDiameter: getFloat(ex, "nozzle_diameter", 0),
	}}
	bed := getMap(doc, "heater_bed")
	st.BedTemp = getFloat(bed, "temperature", 0)
	st.BedTarget = getFloat(bed, "target", 0)
	st.ChamberTemp = getFloat(getMap(doc, "temperature_sensor chamber_temp"), "temperature", 0)

	st.AMS, st.Trays = parseCFS(doc)
	st.PrintSlots = printSlots(getMap(getMap(doc, "box"), "map"), st.Trays)

	if led := getMap(doc, "output_pin LED"); led != nil {
		if getFloat(led, "value", 0) > 0 {
			st.Light = "on"
		} else {
			st.Light = "off"
		}
	}
}

// parseCFS reads the Creality Filament System ("box": up to four units T1..T4 with
// four slots A..D each) and the external spool holder ("filament_rack").
func parseCFS(doc map[string]any) ([]printer.AMSUnit, []printer.Tray) {
	units := []printer.AMSUnit{}
	trays := []printer.Tray{}

	box := getMap(doc, "box")
	// same_material: [[material code, color, [slots], material name], ...]
	names := map[string]string{}
	if list, ok := box["same_material"].([]any); ok {
		for _, e := range list {
			if a, ok := e.([]any); ok && len(a) >= 4 {
				code, _ := a[0].(string)
				name, _ := a[3].(string)
				if code != "" && name != "" {
					names[code] = name
				}
			}
		}
	}

	for n := 1; n <= 4; n++ {
		u := getMap(box, fmt.Sprintf("T%d", n))
		if u == nil || getStr(u, "state") != "connect" {
			continue
		}
		unit := printer.AMSUnit{
			ID:       n - 1,
			Name:     getStr(u, "type"),
			Serial:   cleanVal(getStr(u, "sn")),
			Firmware: cleanVal(getStr(u, "version")),
			Extruder: 0,
			Humidity: getInt(u, "dry_and_humidity", -1),
			Temp:     getFloat(u, "temperature", 0),
		}
		if unit.Name == "" || unit.Name == "None" {
			unit.Name = "CFS"
		}
		units = append(units, unit)

		// "filament": the letter of the slot the filament is fed from
		// ("None" when none), as the printer shows the active slot.
		feeding := -1
		if f := strings.ToUpper(strings.TrimSpace(getStr(u, "filament"))); len(f) == 1 && f[0] >= 'A' && f[0] <= 'D' {
			feeding = int(f[0] - 'A')
		}
		materials := strList(u["material_type"])
		colors := strList(u["color_value"])
		vendors := strList(u["vender"])
		for slot := 0; slot < 4; slot++ {
			tr := printer.Tray{Unit: unit.ID, Slot: slot, Extruder: 0, RemainPct: -1, RemainG: -1, Active: slot == feeding}
			code := at(materials, slot)
			// The CFS keeps the material and colour of a spool taken out; the
			// vendor "none" says the slot is empty ("unknown": a spool without
			// RFID is in). A spool without RFID put in an empty slot shows
			// vendor "unknown" with no material: in, but nobody said what it is.
			vendor := strings.ToLower(strings.TrimSpace(at(vendors, slot)))
			if vendor == "none" || (vendor == "" && (code == "" || code == "-1")) {
				tr.Empty = true
				trays = append(trays, tr)
				continue
			}
			// Code 0: a description the printer did not find in its catalogue.
			if code == "" || code == "-1" || code == "0" {
				tr.Unidentified = true
				trays = append(trays, tr)
				continue
			}
			tr.Type = names[code]
			if tr.Type == "" {
				tr.Type = "code " + code
			}
			tr.ProfileID = code
			tr.Color = creColor(at(colors, slot))
			if v := at(vendors, slot); !unknownVendor(v) {
				tr.RFID = true
				tr.Brand = v
			}
			trays = append(trays, tr)
		}
	}

	// Auto refill on: the slots of one same_material entry (same material and
	// colour) are spools the printer switches between when one runs out.
	if getInt(box, "auto_refill", 0) == 1 {
		group := 0
		if list, ok := box["same_material"].([]any); ok {
			for _, e := range list {
				a, ok := e.([]any)
				if !ok || len(a) < 3 {
					continue
				}
				slots, _ := a[2].([]any)
				if len(slots) < 2 {
					continue
				}
				group++
				for _, sv := range slots {
					name, _ := sv.(string)
					// "T1B": unit 1, slot B.
					if len(name) != 3 || name[0] != 'T' || name[1] < '1' || name[1] > '4' || name[2] < 'A' || name[2] > 'D' {
						continue
					}
					unit, slot := int(name[1]-'1'), int(name[2]-'A')
					for i := range trays {
						if trays[i].Unit == unit && trays[i].Slot == slot && !trays[i].Empty {
							trays[i].Linked = group
						}
					}
				}
			}
		}
	}

	if rack := getMap(doc, "filament_rack"); rack != nil {
		tr := printer.Tray{Unit: -1, Slot: 0, Extruder: 0, RemainPct: -1, RemainG: -1}
		code := getStr(rack, "material_type")
		if code == "" || code == "-1" {
			tr.Empty = true
		} else {
			tr.Type = names[code]
			if tr.Type == "" {
				tr.Type = "code " + code
			}
			tr.ProfileID = code
			tr.Color = creColor(getStr(rack, "color_value"))
			if v := getStr(rack, "vender"); !unknownVendor(v) {
				tr.RFID = true
				tr.Brand = v
			}
		}
		trays = append(trays, tr)
	}
	return units, trays
}

// printSlots is the CFS slot of every tool of the G-code (T0 = slot A of box
// 1, T4 = slot A of box 2): box.map says where the printer takes each from. An
// empty slot feeds nothing (the print runs from the spool holder).
func printSlots(m map[string]any, trays []printer.Tray) []*printer.TrayRef {
	var out []*printer.TrayRef
	for n := 0; n < 16; n++ {
		name := getStr(m, fmt.Sprintf("T%d%c", n/4+1, 'A'+n%4))
		if len(name) != 3 || name[0] != 'T' {
			continue
		}
		for _, t := range trays {
			if t.Unit == int(name[1]-'1') && t.Slot == int(name[2]-'A') && t.Unit >= 0 && !t.Empty {
				for len(out) <= n {
					out = append(out, nil)
				}
				out[n] = &printer.TrayRef{Unit: t.Unit, Slot: t.Slot}
			}
		}
	}
	return out
}

// creColor converts Creality colors ("08a43ff" = 0 + RRGGBB) to RRGGBB.
func creColor(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "-1" {
		return ""
	}
	if len(s) == 7 {
		s = s[1:]
	}
	if len(s) != 6 {
		return ""
	}
	return strings.ToUpper(s)
}

func unknownVendor(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "-1", "none", "unknown", "generic": // generic: written by the farm for a spool without a tag
		return true
	}
	return false
}

func cleanVal(s string) string {
	if s == "-1" || s == "None" {
		return ""
	}
	return s
}

// --- loose JSON helpers ---

func getMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	return v
}

func getStr(m map[string]any, key string) string {
	switch t := m[key].(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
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
	f := getFloat(m, key, math.NaN())
	if math.IsNaN(f) {
		return def
	}
	return int(f)
}

func strList(v any) []string {
	a, _ := v.([]any)
	out := make([]string, len(a))
	for i, e := range a {
		switch t := e.(type) {
		case string:
			out[i] = t
		case float64:
			out[i] = strconv.FormatFloat(t, 'f', -1, 64)
		}
	}
	return out
}

func at(a []string, i int) string {
	if i < len(a) {
		return a[i]
	}
	return ""
}

// productName turns a Creality hostname such as "K2Plus-F6B5" into a model name.
func productName(hostname string) (name string, creality bool) {
	base := hostname
	if i := strings.LastIndex(base, "-"); i > 0 {
		base = base[:i]
	}
	known := map[string]string{
		"K2Plus": "Creality K2 Plus", "K2Pro": "Creality K2 Pro", "K2": "Creality K2",
		"K1Max": "Creality K1 Max", "K1C": "Creality K1C", "K1SE": "Creality K1 SE", "K1": "Creality K1",
	}
	if n, ok := known[base]; ok {
		return n, true
	}
	return hostname, false
}
