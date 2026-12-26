// Package operator turns the farm's state into tasks for the person in the
// printer room: prints that stopped, plates to take off, errors to look at,
// and questions about spools the printers cannot name (a spool put in after a
// runout or changed while the farm watched). The printer's report stays the
// source of truth: a task goes away when the printer says it is done.
package operator

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Reasons for a spool question.
const (
	ReasonRunout  = "runout"  // the filament ran out and a spool goes in
	ReasonChanged = "changed" // a spool without a tag was put in
)

// doneFor is how long answered and closed questions stay in the done list.
const doneFor = 24 * time.Hour

// Drivers gives the driver of a printer.
type Drivers interface {
	Driver(id string) (printer.Driver, bool)
}

type slotRef struct{ unit, slot, ext int }

func refOf(t printer.Tray) slotRef { return slotRef{t.Unit, t.Slot, t.ExtID} }

type desc struct{ typ, brand, color, profile string }

// since is when a printer entered its current state, as the farm saw it.
type since struct {
	state printer.State
	at    time.Time
}

// Service keeps the operator's tasks.
type Service struct {
	log       *slog.Logger
	hub       *hub.Hub
	store     *store.Store
	drivers   Drivers
	filaments map[string]presets.SystemFilament

	planned func(printerID string, unit, slot int) bool

	mu         sync.Mutex
	since      map[string]since
	lastActive map[string]slotRef          // the slot that fed the print last, per printer
	known      map[string]map[slotRef]desc // last description the farm trusted, per slot
	open       map[int64]*store.SpoolAsk   // open questions by id
	// dismissed: printer errors the operator hid, per printer, by code.
	dismissed map[string]map[string]time.Time // printer -> code -> last reported
	// asked: a runout question was made for the pause a printer is in now.
	asked map[string]bool
	// toName: answers the printer could not be told yet (it was busy); told
	// when it is idle again.
	toName map[int64]*store.SpoolAsk
	// pendingSlots: slot settings made while the printer printed (SetLater).
	pendingSlots map[string]map[slotRef]*PendingSlot
	// loads: the open calls to load spools, by printer (loads.go).
	loads map[string]*LoadCall
	// resumes: prints stopped for a runout that the farm resumes itself (autoresume.go).
	resumes map[string]*autoResume
	// codes: Creality material codes by material, learned from the slots.
	codes   map[string]string
	setSlot func(context.Context, string, printer.SlotSetting) error // test hook
	// chips waits until the chips of a printer are read (may be nil): what the
	// tag says goes before what a person said.
	chips func(ctx context.Context, printerID string)
}

// UseChips lets the service wait for the spool chips of a printer before it
// tells the printer what its slots hold.
func (s *Service) UseChips(wait func(ctx context.Context, printerID string)) { s.chips = wait }

// afterChips waits for the chips and returns the printer as it is then.
func (s *Service) afterChips(ctx context.Context, st printer.Status) printer.Status {
	if s.chips == nil {
		return st
	}
	s.chips(ctx, st.ID)
	if now, ok := s.hub.Get(st.ID); ok {
		return now
	}
	return st
}

// New creates the service. filaments may be nil.
func New(log *slog.Logger, h *hub.Hub, st *store.Store, d Drivers, filaments map[string]presets.SystemFilament) *Service {
	return &Service{log: log, hub: h, store: st, drivers: d, filaments: filaments,
		since: map[string]since{}, lastActive: map[string]slotRef{}, known: map[string]map[slotRef]desc{},
		open: map[int64]*store.SpoolAsk{}, asked: map[string]bool{}, toName: map[int64]*store.SpoolAsk{},
		pendingSlots: map[string]map[slotRef]*PendingSlot{}, codes: map[string]string{}, loads: map[string]*LoadCall{},
		resumes: map[string]*autoResume{}}
}

// Run follows the hub until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if asks, err := s.store.SpoolAsks(ctx, time.Now()); err == nil {
		s.mu.Lock()
		for i := range asks {
			if asks[i].ClosedAt.IsZero() {
				a := asks[i]
				s.open[a.ID] = &a
				if a.Reason == ReasonRunout {
					s.asked[a.PrinterID] = true
				} else {
					s.hub.MarkSlotUnsure(a.PrinterID, a.Unit, a.Slot, a.ExtID, "", "")
				}
			}
		}
		s.mu.Unlock()
	} else {
		s.log.Error("operator: load questions", "err", err)
	}
	s.loadPending(ctx)
	s.loadLoads(ctx)
	s.loadCodes(ctx)
	s.loadDismissed(ctx)
	msgs, cancel := s.hub.Subscribe()
	defer cancel()
	for _, st := range s.hub.Snapshot() {
		s.onStatus(ctx, st)
	}
	tick := time.NewTicker(resumeTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.autoResume(ctx, time.Now())
		case m, ok := <-msgs:
			if !ok {
				return
			}
			switch {
			case m.Event != nil:
				s.onEvent(ctx, *m.Event)
			case m.Printer != nil:
				s.onStatus(ctx, *m.Printer)
			}
		}
	}
}

// busy: a print is on the printer (running, paused or starting).
// free: the printer reports it does not print (a slot can be set).
func free(st printer.State) bool {
	return st == printer.StateIdle || st == printer.StateFinished || st == printer.StateFailed
}

func busy(st printer.State) bool {
	return st == printer.StatePrinting || st == printer.StatePaused || st == printer.StatePreparing
}

// Runout tells whether a paused printer stopped because filament ran out.
func Runout(st printer.Status) bool {
	if st.Runout != nil {
		return st.Runout.Stopped
	}
	texts := []string{st.PrintErrorText}
	for _, e := range st.Errors {
		texts = append(texts, e.Text)
	}
	for _, t := range texts {
		t = strings.ToLower(t)
		if strings.Contains(t, "ran out") || strings.Contains(t, "run out") || strings.Contains(t, "runout") {
			return true
		}
	}
	return false
}

func (s *Service) onStatus(ctx context.Context, st printer.Status) {
	s.dropLoadOnPrint(ctx, st)
	if !st.Online {
		return // offline: nothing is known, keep what was
	}
	now := time.Now()
	s.mu.Lock()
	if cur, ok := s.since[st.ID]; !ok || cur.state != st.State {
		s.since[st.ID] = since{st.State, now}
	}
	known := s.known[st.ID]
	if known == nil {
		known = map[slotRef]desc{}
		s.known[st.ID] = known
	}
	for _, t := range st.Trays {
		// An empty slot is not what feeds: an H2S whose AMS slot runs out
		// reports the (empty) external spool as fed (snow 0xFF00) while the
		// rest of the filament still goes through the tube.
		if t.Active && !t.Empty && st.State == printer.StatePrinting {
			s.lastActive[st.ID] = refOf(t)
		}
		if !t.Empty && !t.Unidentified && !t.Unverified && t.Type != "" {
			known[refOf(t)] = desc{t.Type, t.Brand, t.Color, t.ProfileID}
		}
	}
	s.learnCodesLocked(st)
	var toClose []*store.SpoolAsk
	for _, a := range s.open {
		if a.PrinterID != st.ID {
			continue
		}
		tr, found := tray(st, slotRef{a.Unit, a.Slot, a.ExtID})
		switch {
		case a.Reason == ReasonRunout && st.State == printer.StatePrinting:
			toClose = append(toClose, a) // printing again: no answer = the same
		case a.Reason == ReasonChanged && a.JobID != 0 && free(st.State):
			toClose = append(toClose, a) // the print it was asked for is over
		case !found:
			// The printer has not reported this slot (yet, e.g. right after a
			// restart): nothing is known.
		case a.Reason == ReasonChanged && tr.Empty:
			toClose = append(toClose, a) // taken out again
		case a.Reason == ReasonChanged && !tr.Unverified && !tr.Unidentified && !tr.Reading && tr.Type != "":
			// Named on the printer (screen, slicer, tag): that is the answer.
			a.Answer, a.AnsweredAt = store.AnswerOther, now
			if strings.EqualFold(tr.Type, a.PrevType) && strings.EqualFold(tr.Color, a.PrevColor) {
				a.Answer = store.AnswerSame
			}
			a.Type, a.Brand, a.Color, a.ProfileID = tr.Type, tr.Brand, tr.Color, tr.ProfileID
			toClose = append(toClose, a)
		}
	}
	if st.State != printer.StatePaused {
		delete(s.asked, st.ID)
	}
	ref, haveRef := s.lastActive[st.ID]
	if st.Runout != nil {
		ref, haveRef = slotRef{unit: st.Runout.Unit, slot: st.Runout.Slot}, true
	}
	needRunout := st.State == printer.StatePaused && Runout(st) && haveRef && !s.asked[st.ID] && !s.isPlanned(st.ID, ref)
	if needRunout {
		s.asked[st.ID] = true
		for _, a := range s.open {
			if a.PrinterID == st.ID && (slotRef{a.Unit, a.Slot, a.ExtID}) == ref {
				needRunout = false // the spool is in already and asked about
			}
		}
	}
	prev := known[ref]
	if prev.typ == "" && st.Runout != nil {
		prev = desc{typ: st.Runout.Type, color: st.Runout.Color}
	}
	var name []*store.SpoolAsk
	var later []*PendingSlot
	if !busy(st.State) {
		for id, a := range s.toName {
			if a.PrinterID == st.ID {
				name = append(name, a)
				delete(s.toName, id)
			}
		}
		// Only a printer that says it is free gets them, and only for slots it
		// reports (right after a start the first report may not be in yet).
		if free(st.State) {
			for k, p := range s.pendingSlots[st.ID] {
				if _, ok := tray(st, k); ok {
					later = append(later, p)
					delete(s.pendingSlots[st.ID], k)
				}
			}
			if len(later) > 0 {
				s.savePendingLocked()
			}
		}
	}
	s.mu.Unlock()
	if len(later) > 0 {
		go s.applyPending(ctx, st, later)
	}

	for _, a := range toClose {
		s.close(ctx, a, now)
	}
	for _, a := range name {
		go func() {
			s.afterChips(ctx, st)
			if !s.nameOnPrinter(ctx, a, true) {
				s.mu.Lock()
				s.toName[a.ID] = a
				s.mu.Unlock()
			}
		}()
	}
	if needRunout {
		tr, _ := tray(st, ref)
		a := &store.SpoolAsk{PrinterID: st.ID, Unit: ref.unit, Slot: ref.slot, ExtID: ref.ext,
			SlotName: slotName(st, tr), JobID: s.jobOf(ctx, st.ID), Reason: ReasonRunout, CreatedAt: now,
			PrevType: prev.typ, PrevBrand: prev.brand, PrevColor: prev.color, PrevProfile: prev.profile}
		s.add(ctx, a)
	}
}

// UsePlanned sets who knows what goes into a slot already (leftovers mode):
// no question is asked about those.
func (s *Service) UsePlanned(f func(printerID string, unit, slot int) bool) { s.planned = f }

func (s *Service) isPlanned(id string, r slotRef) bool {
	return s.planned != nil && r.ext == 0 && r.unit >= 0 && s.planned(id, r.unit, r.slot)
}

func (s *Service) onEvent(ctx context.Context, e printer.Event) {
	if e.Kind != "spool_inserted" {
		return
	}
	unit, _ := e.Data["unit"].(int)
	slot, _ := e.Data["slot"].(int)
	ext, _ := e.Data["ext_id"].(int)
	rfid, _ := e.Data["rfid"].(bool)
	ref := slotRef{unit, slot, ext}
	st, ok := s.hub.Get(e.PrinterID)
	if !ok {
		return
	}
	if s.isPlanned(e.PrinterID, ref) {
		return
	}
	tr, _ := tray(st, ref)

	s.mu.Lock()
	var existing *store.SpoolAsk
	for _, a := range s.open {
		if a.PrinterID == e.PrinterID && a.Unit == unit && a.Slot == slot && a.ExtID == ext {
			existing = a
		}
	}
	prev := s.known[e.PrinterID][ref]
	// A spool put in for a runout that was already answered: no new question.
	forRunout := st.State == printer.StatePaused && s.asked[e.PrinterID] && s.lastActive[e.PrinterID] == ref
	s.mu.Unlock()
	if forRunout && existing == nil {
		return
	}

	switch {
	case rfid && existing != nil:
		// The tag names the spool: that is the answer.
		answer := store.AnswerOther
		if strings.EqualFold(tr.Type, existing.PrevType) && strings.EqualFold(tr.Color, existing.PrevColor) {
			answer = store.AnswerSame
		}
		existing.Answer, existing.AnsweredAt = answer, time.Now()
		existing.Type, existing.Brand, existing.Color, existing.ProfileID = tr.Type, tr.Brand, tr.Color, tr.ProfileID
		s.close(ctx, existing, time.Now())
	case rfid, existing != nil:
		// A tag names it, or the question is already there (runout).
	default:
		job := int64(0)
		if busy(st.State) {
			// -1: during a print the farm has no record of.
			if job = s.jobOf(ctx, e.PrinterID); job == 0 {
				job = -1
			}
		}
		s.add(ctx, &store.SpoolAsk{PrinterID: e.PrinterID, Unit: unit, Slot: slot, ExtID: ext,
			SlotName: slotName(st, tr), JobID: job, Reason: ReasonChanged, CreatedAt: time.Now(),
			PrevType: prev.typ, PrevBrand: prev.brand, PrevColor: prev.color, PrevProfile: prev.profile})
	}
}

func (s *Service) jobOf(ctx context.Context, printerID string) int64 {
	j, err := s.store.OpenJob(ctx, printerID)
	if err != nil || j == nil {
		return 0
	}
	return j.ID
}

func (s *Service) add(ctx context.Context, a *store.SpoolAsk) {
	if err := s.store.AddSpoolAsk(ctx, a); err != nil {
		s.log.Error("operator: add question", "err", err)
		return
	}
	s.mu.Lock()
	s.open[a.ID] = a
	s.mu.Unlock()
	s.log.Info("operator: spool question", "printer", a.PrinterID, "slot", a.SlotName, "reason", a.Reason, "job", a.JobID)
}

// close ends a question; without an answer it counts as the same filament.
func (s *Service) close(ctx context.Context, a *store.SpoolAsk, at time.Time) {
	if a.Answer == "" {
		a.Answer, a.AnsweredAt = store.AnswerDefault, at
		a.Type, a.Brand, a.Color, a.ProfileID = a.PrevType, a.PrevBrand, a.PrevColor, a.PrevProfile
	}
	a.ClosedAt = at
	if err := s.store.SaveSpoolAskAnswer(ctx, a); err != nil {
		s.log.Error("operator: close question", "err", err)
	}
	s.mu.Lock()
	delete(s.open, a.ID)
	s.mu.Unlock()
	s.log.Info("operator: spool question closed", "printer", a.PrinterID, "slot", a.SlotName, "answer", a.Answer,
		"type", a.Type, "color", a.Color)
}

func tray(st printer.Status, r slotRef) (printer.Tray, bool) {
	for _, t := range st.Trays {
		if refOf(t) == r {
			return t, true
		}
	}
	return printer.Tray{}, false
}

// slotName is the name of a slot as printed on the unit: A1..D4 on a Bambu
// AMS, 1A..4D on a Creality CFS, "Ext" for an external spool.
func slotName(st printer.Status, t printer.Tray) string { return printer.SlotName(st, t) }

// sortTasks puts the most urgent first, then the oldest.
func sortTasks(ts []Task) {
	rank := map[string]int{LevelCritical: 0, LevelWarning: 1, LevelNotice: 2, LevelInfo: 3}
	sort.SliceStable(ts, func(i, j int) bool {
		if rank[ts[i].Level] != rank[ts[j].Level] {
			return rank[ts[i].Level] < rank[ts[j].Level]
		}
		return ts[i].Since.Before(ts[j].Since)
	})
}
