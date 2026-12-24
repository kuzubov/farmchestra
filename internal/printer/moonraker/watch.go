package moonraker

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// CodeRunout is the farm's own error code for "a spool ran out": a Creality
// printer reports it as a flag, not as an error with a code.
const CodeRunout = "filament_runout"

// keyNoFilament is what a K2 sends when it stops for a spool that ran out:
// "filament error, no filament detected at box extrude position".
const keyNoFilament = "key839"

const (
	// A fault reported while the print goes on is shown this long.
	faultFor = 10 * time.Minute
	// After the end of a print its faults stay long enough to be recorded as
	// the reason, not longer: the next print must not see them.
	faultAfterEnd = time.Minute
)

// fault is an error the printer sent ("!! {code, msg, values}"). It is sent
// once and never taken back.
type fault struct {
	code, text string
	at         time.Time
}

// watch follows what a Creality printer tells only by a change or once: a
// spool that ran out, errors, and a pause that is being ended.
//
// The flag box.filament_useup stays on after a print and falls only when the
// next one loads its filament (minutes after its start), so only a rise seen
// during a print counts.
type watch struct {
	state   string // print_stats.state
	useup   int    // box.filament_useup, -1 = not seen yet
	feed    *printer.Tray
	runout  *printer.Runout
	faults  []fault
	settled bool // paused, and the printer is done with stopping
	endedAt time.Time
	// resuming: paused, but working again (heats, feeds filament, purges).
	resuming bool
}

func newWatch() watch { return watch{useup: -1} }

// observe takes in the merged printer document after a change.
func (w *watch) observe(doc map[string]any, now time.Time) {
	state := getStr(getMap(doc, "print_stats"), "state")
	if state != w.state {
		switch state {
		case "paused":
			w.settled = false
		case "printing":
			w.runout, w.faults = nil, nil
			if w.state != "paused" {
				w.feed = nil
			}
		default:
			w.runout, w.endedAt = nil, now
		}
		w.state = state
	}
	busy := getStr(getMap(doc, "idle_timeout"), "state") == "Printing"
	if state == "paused" && !busy {
		w.settled = true
	}
	w.resuming = state == "paused" && w.settled && busy

	_, trays := parseCFS(doc)
	if state == "printing" {
		for _, t := range trays {
			if t.Active && !t.Empty {
				t := t
				w.feed = &t
			}
		}
	}

	box := getMap(doc, "box")
	useup := getInt(box, "filament_useup", -1)
	switch {
	case w.useup == 0 && useup == 1 && w.feed != nil && (state == "printing" || state == "paused"):
		w.runout = runoutOf(*w.feed, now)
		if getInt(box, "auto_refill", 0) == 1 {
			for _, t := range trays {
				if !t.Empty && !(t.Unit == w.feed.Unit && t.Slot == w.feed.Slot) && t.Type == w.feed.Type && t.Color == w.feed.Color {
					w.runout.Backup = true
				}
			}
		}
	case w.useup == 1 && useup == 0 && state == "printing":
		w.runout = nil // it went on from another slot by itself
	}
	w.useup = useup
}

func runoutOf(t printer.Tray, now time.Time) *printer.Runout {
	return &printer.Runout{Unit: t.Unit, Slot: t.Slot, Type: t.Type, Color: t.Color, At: now}
}

// message takes in one line of notify_gcode_response; it reports whether the
// line was an error with a code.
func (w *watch) message(line string, doc map[string]any, now time.Time) bool {
	body, ok := strings.CutPrefix(line, "!!")
	if !ok {
		return false
	}
	var m struct {
		Code   string `json:"code"`
		Msg    string `json:"msg"`
		Values []any  `json:"values"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &m) != nil || m.Code == "" {
		return false
	}
	unit, slot, hasSlot := faultSlot(m.Values)
	if w.runout != nil {
		w.runout.Faults++
	}
	if m.Code == keyNoFilament && hasSlot && (w.state == "paused" || w.state == "printing") {
		if w.runout == nil {
			// The flag was not seen (the farm was started in between): an empty
			// slot says the same. With a spool in it something else is wrong.
			_, trays := parseCFS(doc)
			for _, t := range trays {
				if t.Unit == unit && t.Slot == slot && t.Empty {
					if w.feed != nil && w.feed.Unit == unit && w.feed.Slot == slot {
						t.Type, t.Color = w.feed.Type, w.feed.Color
					}
					w.runout = runoutOf(t, now)
				}
			}
		}
		if w.runout != nil && w.runout.Unit == unit && w.runout.Slot == slot {
			w.runout.Stopped, w.runout.Backup = true, false
			return true
		}
	}
	text := m.Msg
	if text == "" {
		text = "printer error"
	}
	if hasSlot {
		text += " (slot " + cfsSlot(unit, slot) + ")"
	}
	kept := []fault{{m.Code, text, now}}
	for _, f := range w.faults {
		if f.code != m.Code {
			kept = append(kept, f)
		}
	}
	w.faults = kept
	return true
}

// faultSlot reads the slot out of the values of an error: [1, "B"].
func faultSlot(v []any) (unit, slot int, ok bool) {
	if len(v) != 2 {
		return 0, 0, false
	}
	n, ok1 := v[0].(float64)
	l, ok2 := v[1].(string)
	if !ok1 || !ok2 || n < 1 || n > 4 || len(l) != 1 || l[0] < 'A' || l[0] > 'D' {
		return 0, 0, false
	}
	return int(n) - 1, int(l[0] - 'A'), true
}

func cfsSlot(unit, slot int) string { return fmt.Sprintf("%d%c", unit+1, 'A'+slot) }

// apply writes what was seen into the status.
func (w *watch) apply(st *printer.Status, now time.Time) {
	if w.resuming {
		st.Resuming = true
		st.Stage = "Heating and feeding filament"
	}
	if r := w.runout; r != nil {
		c := *r
		st.Runout = &c
		slot := cfsSlot(r.Unit, r.Slot)
		e := printer.HMSError{Code: CodeRunout}
		switch {
		case r.Stopped:
			e.Own, e.Text = "critical", "Filament ran out in "+slot
		case r.Backup:
			e.Own, e.Text = "info", "Filament ran out in "+slot+", the printer goes on from a slot with the same filament"
		default:
			e.Own = "warning"
			e.Text = "Filament ran out in " + slot + ": the print goes on with what is left in the tube, then the printer stops. Have a new spool ready"
			if r.Type != "" {
				e.Text += ": " + strings.TrimSpace(r.Type+" #"+r.Color)
			}
		}
		st.Errors = append(st.Errors, e)
	}
	for _, f := range w.faults {
		level := "critical"
		switch w.state {
		case "paused":
		case "printing":
			if level = "warning"; now.Sub(f.at) > faultFor {
				continue
			}
		default:
			if now.Sub(w.endedAt) > faultAfterEnd {
				continue
			}
		}
		st.Errors = append(st.Errors, printer.HMSError{Code: f.code, Own: level, Text: f.text})
	}
}
