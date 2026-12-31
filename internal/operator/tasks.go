package operator

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Task levels, most urgent first.
const (
	LevelCritical = "critical" // a print stands still or the printer stopped it
	LevelWarning  = "warning"  // something to check while the print goes on
	LevelNotice   = "notice"   // the next print waits for a person
	LevelInfo     = "info"
)

// Task kinds.
const (
	KindStopped = "stopped" // a print is paused
	KindBed     = "bed"     // a finished print waits to be taken off
	KindError   = "error"   // the printer reports an error, the print goes on
	KindSpool   = "spool"   // say what a spool is
	KindLoad    = "load"    // put spools in for the next print (a person called)
	KindService = "service" // service the printer (the manager planned it for today)
)

// SlotRef names one slot of a printer.
type SlotRef struct {
	Unit  int    `json:"unit"`
	Slot  int    `json:"slot"`
	ExtID int    `json:"ext_id,omitempty"`
	Name  string `json:"name"`
}

// Task is one thing for the operator to do at a printer.
type Task struct {
	ID        string    `json:"id"` // stable while the task lasts
	Kind      string    `json:"kind"`
	Level     string    `json:"level"`
	PrinterID string    `json:"printer_id"`
	Since     time.Time `json:"since"`
	// Reason is what the printer says (error text), when it says something.
	Reason string `json:"reason,omitempty"`
	// Code is the printer's code of the error (task "error"): it can be hidden.
	Code string `json:"code,omitempty"`
	// Runout: the print stopped because the filament ran out of Slot.
	Runout bool `json:"runout,omitempty"`
	// Auto: the farm resumes this print itself once the spool is in.
	Auto *Auto    `json:"auto,omitempty"`
	Slot *SlotRef `json:"slot,omitempty"`
	// Ask is the spool question of this task, when there is one.
	Ask *store.SpoolAsk `json:"ask,omitempty"`
	// Bed: the print waiting to be taken off.
	Bed *printer.BedJob `json:"bed,omitempty"`
	// Load: the spools to put in (task "load").
	Load *LoadCall `json:"load,omitempty"`
	// Service: the service order (task "service").
	Service *store.ServiceOrder `json:"service,omitempty"`
}

// Overview is the operator page.
type Overview struct {
	Tasks []Task           `json:"tasks"`
	Done  []store.SpoolAsk `json:"done"` // questions closed lately
	// Pending are slot settings waiting for their printer to finish its print.
	Pending []PendingSlot `json:"pending"`
	// Hidden are the error codes the operator hid, per printer: the wall
	// monitor leaves them off the printer cards too.
	Hidden map[string][]string `json:"hidden"`
}

// Overview builds the tasks from the printers' state and the open questions.
func (s *Service) Overview(ctx context.Context) (*Overview, error) {
	recent, err := s.store.SpoolAsks(ctx, time.Now().Add(-doneFor))
	if err != nil {
		return nil, err
	}
	out := &Overview{Tasks: []Task{}, Done: []store.SpoolAsk{}, Hidden: map[string][]string{}}
	open := map[string][]store.SpoolAsk{}
	for _, a := range recent {
		if a.ClosedAt.IsZero() {
			open[a.PrinterID] = append(open[a.PrinterID], a)
		} else {
			out.Done = append(out.Done, a)
		}
	}
	for _, st := range s.hub.Snapshot() {
		if !st.Online {
			continue
		}
		s.mu.Lock()
		at := s.since[st.ID].at
		s.mu.Unlock()
		asks := open[st.ID]
		switch {
		case st.State == printer.StatePaused:
			t := Task{ID: "stopped:" + st.ID, Kind: KindStopped, Level: LevelCritical, PrinterID: st.ID, Since: at,
				Reason: reason(st), Runout: Runout(st)}
			// The runout question belongs to this task.
			for i, a := range asks {
				if a.Reason == ReasonRunout {
					a := a
					t.Ask = &a
					t.Slot = &SlotRef{a.Unit, a.Slot, a.ExtID, a.SlotName}
					t.Runout = true // also when the farm was restarted during the pause
					asks = append(asks[:i:i], asks[i+1:]...)
					break
				}
			}
			if t.Ask == nil {
				// Answered already: show the answer of this pause.
				for _, d := range out.Done {
					if d.PrinterID == st.ID && d.Reason == ReasonRunout && !d.CreatedAt.Before(at) {
						d := d
						t.Ask = &d
						t.Slot = &SlotRef{d.Unit, d.Slot, d.ExtID, d.SlotName}
						break
					}
				}
			}
			if r := st.Runout; t.Slot == nil && r != nil {
				t.Slot = &SlotRef{Unit: r.Unit, Slot: r.Slot, Name: slotName(st, printer.Tray{Unit: r.Unit, Slot: r.Slot})}
			}
			t.Auto = s.autoState(st)
			if st.Resuming {
				t.Level = LevelWarning // nobody has to run
			}
			out.Tasks = append(out.Tasks, t)
		case st.BedJob != nil && !busy(st.State):
			// A print the printer stopped itself needs a person at once; a
			// finished or cancelled one only waits for the plate to be cleared.
			level := LevelNotice
			if st.BedJob.Result == "failed" {
				level = LevelCritical
			}
			out.Tasks = append(out.Tasks, Task{ID: fmt.Sprintf("bed:%s:%d", st.ID, st.BedJob.JobID), Kind: KindBed,
				Level: level, PrinterID: st.ID, Since: st.BedJob.Since, Bed: st.BedJob, Reason: st.BedJob.PrinterReason})
		}
		hidden := s.hiddenCodes(st)
		for c := range hidden {
			out.Hidden[st.ID] = append(out.Hidden[st.ID], c)
		}
		sort.Strings(out.Hidden[st.ID])
		if st.State != printer.StatePaused {
			if r, code := errorReason(st, hidden); r != "" {
				out.Tasks = append(out.Tasks, Task{ID: "error:" + st.ID, Kind: KindError, Level: LevelWarning,
					PrinterID: st.ID, Since: at, Reason: r, Code: code})
			}
		}
		for _, a := range asks {
			a := a
			level := LevelInfo
			if a.JobID != 0 {
				level = LevelWarning
			}
			out.Tasks = append(out.Tasks, Task{ID: fmt.Sprintf("spool:%d", a.ID), Kind: KindSpool, Level: level,
				PrinterID: st.ID, Since: a.CreatedAt, Ask: &a, Slot: &SlotRef{a.Unit, a.Slot, a.ExtID, a.SlotName}})
		}
	}
	online := map[string]bool{}
	for _, st := range s.hub.Snapshot() {
		online[st.ID] = st.Online
	}
	for _, c := range s.Loads() {
		if !online[c.PrinterID] {
			continue
		}
		c := c
		out.Tasks = append(out.Tasks, Task{ID: c.ID, Kind: KindLoad, Level: LevelNotice, PrinterID: c.PrinterID,
			Since: c.At, Load: &c})
	}
	// Services planned for today or before: shown also when the printer is
	// off (it may be switched off for the service).
	if held, err := s.store.ServiceHeld(ctx, store.Today()); err != nil {
		s.log.Warn("operator: service orders", "err", err)
	} else {
		for _, id := range held {
			o, err := s.store.ServiceOrder(ctx, id)
			if err != nil || o == nil {
				continue
			}
			out.Tasks = append(out.Tasks, Task{ID: fmt.Sprintf("service:%d", o.ID), Kind: KindService, Level: LevelNotice,
				PrinterID: o.PrinterID, Since: o.CreatedAt, Service: o})
		}
	}
	sortTasks(out.Tasks)
	out.Pending = s.PendingSlots()
	return out, nil
}

// reason is the most serious thing the printer says that needs a person:
// the print error, else the first critical or warning error.
func reason(st printer.Status) string {
	r, _ := errorReason(st, nil)
	return r
}

// errorReason is reason with the printer's code of it, leaving out the codes
// the operator hid.
func errorReason(st printer.Status, hidden map[string]bool) (string, string) {
	if st.PrintError != "" && st.PrintErrorLevel != "ignore" && st.PrintErrorLevel != "info" && !hidden[st.PrintError] {
		if st.PrintErrorText != "" {
			return st.PrintErrorText, st.PrintError
		}
		return "Print error " + st.PrintError, st.PrintError
	}
	for _, lvl := range []string{"critical", "warning"} {
		for _, e := range st.Errors {
			if e.Level != lvl || hidden[e.Code] {
				continue
			}
			switch {
			case e.Text != "":
				return e.Text, e.Code
			case e.Note != "":
				return e.Note, e.Code
			}
			return "Unknown error " + e.Code, e.Code
		}
	}
	return "", ""
}

// Answer is what the operator says a spool is.
type Answer struct {
	Same      bool   `json:"same"`       // the same filament as before
	ProfileID string `json:"profile_id"` // filament id of a known filament (Bambu)
	Type      string `json:"type"`       // material, when no profile is given
	Brand     string `json:"brand"`
	Color     string `json:"color"` // RRGGBB, RRGGBB80 when see-through
}

// Errors of Answer.
var (
	ErrNoQuestion = errors.New("no such question")
	ErrBadAnswer  = errors.New("say the material and colour")
)

// Answer records the operator's answer to a question (also after it closed:
// a late answer corrects the default). When the printer is not printing and
// can be told, the farm names the slot on the printer too.
func (s *Service) Answer(ctx context.Context, id int64, in Answer) (*store.SpoolAsk, error) {
	a, err := s.store.SpoolAsk(ctx, id)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, ErrNoQuestion
	}
	if in.Same {
		a.Answer = store.AnswerSame
		a.Type, a.Brand, a.Color, a.ProfileID = a.PrevType, a.PrevBrand, a.PrevColor, a.PrevProfile
	} else {
		in.Color = colorlab.Code(in.Color)
		if f, ok := s.filaments[in.ProfileID]; ok {
			in.Type, in.Brand = f.Type, f.Name
		} else if st, ok := s.hub.Get(a.PrinterID); ok && st.Brand != "bambu" && in.ProfileID == "" {
			// Creality: the material's code, as learned from the slots.
			in.ProfileID = s.CrealityCode(in.Type)
		}
		if in.Type == "" || in.Color == "" {
			return nil, ErrBadAnswer
		}
		a.Answer = store.AnswerOther
		a.Type, a.Brand, a.Color, a.ProfileID = in.Type, in.Brand, in.Color, in.ProfileID
	}
	now := time.Now()
	a.AnsweredAt = now
	if a.ClosedAt.IsZero() {
		a.ClosedAt = now
	}
	if err := s.store.SaveSpoolAskAnswer(ctx, a); err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.open, a.ID)
	s.mu.Unlock()
	s.log.Info("operator: spool answered", "printer", a.PrinterID, "slot", a.SlotName, "answer", a.Answer,
		"filament", a.Brand, "type", a.Type, "color", a.Color)
	s.hub.MarkSlotNamed(a.PrinterID, a.Unit, a.Slot, a.ExtID)
	if !s.nameOnPrinter(ctx, a, false) {
		// Busy (a runout answered during the pause): named when the print is over.
		s.mu.Lock()
		s.toName[a.ID] = a
		s.mu.Unlock()
	}
	return a, nil
}

// nameOnPrinter tells an idle printer what the slot holds, when it can be told
// and the answer names a known filament. It reports false when the printer
// cannot be told now (busy or offline) and should be told later. later: the
// answer is older; the slot is named only when the printer still does not
// know what it holds.
func (s *Service) nameOnPrinter(ctx context.Context, a *store.SpoolAsk, later bool) bool {
	st, ok := s.hub.Get(a.PrinterID)
	if !ok || !st.Online || busy(st.State) {
		return false
	}
	if a.ProfileID == "" || colorlab.Hex(a.Color) == "" {
		return true
	}
	tr, ok := tray(st, slotRef{a.Unit, a.Slot, a.ExtID})
	if !ok || tr.Empty || tr.RFID || tr.Unit < 0 {
		return true
	}
	if later && !tr.Unverified && !tr.Unidentified &&
		strings.EqualFold(tr.Type, a.Type) && strings.EqualFold(tr.Color, a.Color) {
		return true // the printer knows it already
	}
	var set printer.SlotSetting
	name := a.Type
	if st.Brand == "bambu" {
		f, ok := s.filaments[a.ProfileID]
		if !ok {
			return true
		}
		name = f.Name
		set = printer.SlotSetting{Unit: a.Unit, Slot: a.Slot, ProfileID: f.ID, Type: f.Type, Color: a.Color,
			NozzleMin: f.NozzleMin, NozzleMax: f.NozzleMax}
		for _, e := range st.Extruders {
			if e.ID == tr.Extruder {
				set.NozzleDiameter = e.NozzleDiameter
			}
		}
	} else {
		// Creality CFS: the material code the printer reported for the spool
		// (the answer "the same"); the driver refuses anything else.
		set = printer.SlotSetting{Unit: a.Unit, Slot: a.Slot, ProfileID: a.ProfileID, Type: a.Type, Color: a.Color}
	}
	err := s.writeSlot(ctx, a.PrinterID, set)
	s.log.Info("operator: slot named on the printer", "printer", a.PrinterID, "slot", a.SlotName, "filament", name,
		"color", a.Color, "err", err)
	return true
}
