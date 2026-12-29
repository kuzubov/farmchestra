package bambu

import (
	"regexp"
	"strconv"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// startCmd is the command a print was started with. The printer repeats it in
// its reports whoever sent it, so the farm knows the plate and the slots of
// prints sent from a slicer too. An A2L names the slots nowhere else.
type startCmd struct {
	job   string
	plate int
	slots []*printer.TrayRef
}

var plateRe = regexp.MustCompile(`plate_(\d+)\.gcode$`)

// plateOf is the plate of "Metadata/plate_3.gcode", 0 when there is none.
func plateOf(file string) int {
	if m := plateRe.FindStringSubmatch(file); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// readStart reads the start command in a report; nil when it has none.
func readStart(delta map[string]any) *startCmd {
	p := getMap(delta, "print")
	if c, _ := getStr(p, "command"); c != "project_file" {
		return nil
	}
	s := &startCmd{}
	s.job, _ = getStr(p, "subtask_name")
	param, _ := getStr(p, "param")
	s.plate = plateOf(param)
	list, _ := p["ams_mapping2"].([]any)
	for _, e := range list {
		m, _ := e.(map[string]any)
		s.slots = append(s.slots, trayRef(getInt(m, "ams_id", 255), getInt(m, "slot_id", 255)))
	}
	return s
}

// trayRef is a slot by the printer's own ids; nil for a filament not used.
func trayRef(unit, slot int) *printer.TrayRef {
	switch {
	case slot == 255 || unit < 0 || slot < 0:
		return nil
	case unit == extIDMain || unit == extIDSecond:
		return &printer.TrayRef{Unit: -1, ExtID: unit}
	}
	return &printer.TrayRef{Unit: unit, Slot: slot}
}

// apply fills the plate and the slots of the running print. Without the start
// command (the farm came later, or the print was started on the printer's
// screen) they come from the report: gcode_file on an H2, and "mapping", which
// has the slots of an H2 as they are now (it changes when a spool runs out).
func (s *startCmd) apply(doc map[string]any, st *printer.Status) {
	st.PrintPlate, st.PrintSlots = plateOf(st.File), nil
	if s != nil && s.job != "" && s.job == st.Job {
		if s.plate > 0 {
			st.PrintPlate = s.plate
		}
		st.PrintSlots = s.slots
	}
	if len(st.PrintSlots) > 0 {
		return
	}
	list, _ := getMap(doc, "print")["mapping"].([]any)
	for _, e := range list {
		v, ok := e.(float64)
		code := int(v)
		if !ok || code < 0 || code >= feedNone {
			st.PrintSlots = append(st.PrintSlots, nil)
			continue
		}
		st.PrintSlots = append(st.PrintSlots, trayRef(code>>8, code&0xFF))
	}
}
