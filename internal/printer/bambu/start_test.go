package bambu

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestStartCommand(t *testing.T) {
	doc := map[string]any{}
	var start *startCmd
	feed := func(s string) printer.Status {
		var delta map[string]any
		if err := json.Unmarshal([]byte(s), &delta); err != nil {
			t.Fatal(err)
		}
		merge(doc, delta)
		if c := readStart(delta); c != nil {
			start = c
		}
		var st printer.Status
		applyReport(doc, &st)
		start.apply(doc, &st)
		return st
	}
	show := func(st printer.Status) string {
		s := fmt.Sprint(st.PrintPlate)
		for _, r := range st.PrintSlots {
			if r == nil {
				s += " -"
			} else {
				s += fmt.Sprintf(" %d:%d:%d", r.Unit, r.Slot, r.ExtID)
			}
		}
		return s
	}
	check := func(what string, st printer.Status, want string) {
		t.Helper()
		if got := show(st); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	// An H2S, the farm came after the start.
	check("report only", feed(`{"print":{"subtask_name":"old","gcode_file":"/data/Metadata/plate_3.gcode","mapping":[1,65535,2]}}`), "3 0:1:0 - 0:2:0")
	// Sent from Bambu Studio; "mapping" still has the print before.
	check("start", feed(`{"print":{"command":"project_file","subtask_name":"case","param":"Metadata/plate_2.gcode",
		"ams_mapping2":[{"ams_id":0,"slot_id":1},{"ams_id":255,"slot_id":255},{"ams_id":255,"slot_id":0}]}}`), "2 0:1:0 - -1:0:255")
	check("later", feed(`{"print":{"mapping":[3],"mc_percent":5}}`), "2 0:1:0 - -1:0:255")
	// Another print, started on the printer's screen.
	check("next", feed(`{"print":{"subtask_name":"other","gcode_file":"/data/Metadata/plate_1.gcode","mapping":[3]}}`), "1 0:3:0")
	// An A2L: the file has no plate, the AMS Lite is unit 16.
	check("A2L", feed(`{"print":{"command":"project_file","subtask_name":"lite","gcode_file":"lite.gcode.3mf","param":"Metadata/plate_1.gcode",
		"mapping":[],"ams_mapping2":[{"ams_id":16,"slot_id":1}]}}`), "1 16:1:0")
}
