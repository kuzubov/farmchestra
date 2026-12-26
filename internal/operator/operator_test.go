package operator

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

type noDrivers struct{}

func (noDrivers) Driver(string) (printer.Driver, bool) { return nil, false }

func setup(t *testing.T) (*Service, *hub.Hub, context.Context) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.New(log, nil)
	h.Register(printer.Config{ID: "h2d", Label: "3"})
	s := New(log, h, st, noDrivers{}, map[string]presets.SystemFilament{
		"GFA01": {ID: "GFA01", Name: "Bambu PLA Matte", Type: "PLA", NozzleMin: 190, NozzleMax: 240}})
	return s, h, context.Background()
}

func h2d(state printer.State, trays ...printer.Tray) printer.Status {
	return printer.Status{ID: "h2d", Online: true, Brand: "bambu", State: state, Job: "P0023_a7",
		AMS: []printer.AMSUnit{{ID: 0}}, Trays: trays}
}

var (
	pure  = printer.Tray{Unit: 0, Slot: 1, Type: "PLA", Brand: "PLA Pure", Color: "A4DBE8", ProfileID: "GFA19", RFID: true}
	empty = printer.Tray{Unit: 0, Slot: 1, Empty: true}
	unk   = printer.Tray{Unit: 0, Slot: 1, Unidentified: true, Unverified: true}
)

func TestRunoutQuestion(t *testing.T) {
	s, _, ctx := setup(t)
	active := pure
	active.Active = true
	s.onStatus(ctx, h2d(printer.StatePrinting, active))

	paused := h2d(printer.StatePaused, empty)
	paused.PrintError, paused.PrintErrorLevel = "0700_8011", "critical"
	paused.PrintErrorText = "AMS filament ran out. Please insert a new filament into the same AMS slot."
	s.onStatus(ctx, paused)
	s.onStatus(ctx, paused) // repeated reports: one question
	if len(s.open) != 1 {
		t.Fatalf("open questions = %d, want 1", len(s.open))
	}
	var a *store.SpoolAsk
	for _, x := range s.open {
		a = x
	}
	if a.Reason != ReasonRunout || a.SlotName != "A2" || a.PrevBrand != "PLA Pure" || a.PrevColor != "A4DBE8" {
		t.Errorf("question = %+v", a)
	}

	// A spool without a tag goes in: no second question.
	s.onEvent(ctx, printer.Event{PrinterID: "h2d", Kind: "spool_inserted",
		Data: map[string]any{"unit": 0, "slot": 1, "rfid": false}})
	if len(s.open) != 1 {
		t.Fatalf("insert for the runout made another question: %d", len(s.open))
	}

	// The operator says: other filament (PLA Matte of the same colour).
	got, err := s.Answer(ctx, a.ID, Answer{ProfileID: "GFA01", Color: "a4dbe8"})
	if err != nil || got.Answer != store.AnswerOther || got.Brand != "Bambu PLA Matte" || got.Color != "A4DBE8" {
		t.Fatalf("answer = %+v, %v", got, err)
	}
	// Still paused: the answered question is shown with the stopped task, none asked again.
	s.onStatus(ctx, h2d(printer.StatePaused, unk))
	if len(s.open) != 0 {
		t.Errorf("asked again after an answer")
	}
}

// H2S: while the AMS slot runs out the printer reports the empty external
// spool as fed; the question is still for the AMS slot.
func TestRunoutNotOnEmptyExternal(t *testing.T) {
	s, _, ctx := setup(t)
	active := pure
	active.Active = true
	ext := printer.Tray{Unit: -1, Slot: 0, ExtID: 255, Empty: true}
	s.onStatus(ctx, h2d(printer.StatePrinting, active, ext))
	ext.Active = true
	s.onStatus(ctx, h2d(printer.StatePrinting, empty, ext))
	paused := h2d(printer.StatePaused, empty, printer.Tray{Unit: -1, Slot: 0, ExtID: 255, Empty: true})
	paused.PrintErrorText, paused.PrintError = "AMS filament ran out.", "0700_8011"
	s.onStatus(ctx, paused)
	if len(s.open) != 1 {
		t.Fatalf("open questions = %d, want 1", len(s.open))
	}
	for _, a := range s.open {
		if a.SlotName != "A2" {
			t.Errorf("question for %q, want A2", a.SlotName)
		}
	}
}

func TestRunoutDefaultOnResume(t *testing.T) {
	s, _, ctx := setup(t)
	active := pure
	active.Active = true
	s.onStatus(ctx, h2d(printer.StatePrinting, active))
	paused := h2d(printer.StatePaused, empty)
	paused.PrintErrorText, paused.PrintError = "AMS filament ran out.", "0700_8011"
	s.onStatus(ctx, paused)
	s.onStatus(ctx, h2d(printer.StatePrinting, unk))
	if len(s.open) != 0 {
		t.Fatalf("resume must close the question")
	}
	asks, _ := s.store.SpoolAsks(ctx, time.Now().Add(-time.Hour))
	if len(asks) != 1 || asks[0].Answer != store.AnswerDefault || asks[0].Brand != "PLA Pure" {
		t.Errorf("closed = %+v", asks)
	}
}

func TestChangedDuringPrint(t *testing.T) {
	s, h, ctx := setup(t)
	red := printer.Tray{Unit: 0, Slot: 1, Type: "PLA", Color: "DE4343", ProfileID: "GFA01"}
	h.UpdateStatus(h2d(printer.StatePrinting, red))
	s.onStatus(ctx, h2d(printer.StatePrinting, red))
	s.onEvent(ctx, printer.Event{PrinterID: "h2d", Kind: "spool_inserted",
		Data: map[string]any{"unit": 0, "slot": 1, "rfid": false}})
	if len(s.open) != 1 {
		t.Fatalf("open = %d", len(s.open))
	}
	h.UpdateStatus(h2d(printer.StatePrinting, red))
	o, err := s.Overview(ctx)
	if err != nil || len(o.Tasks) != 1 || o.Tasks[0].Kind != KindSpool || o.Tasks[0].Level != LevelWarning {
		t.Fatalf("tasks = %+v, %v", o, err)
	}
	// The print ends: no answer = the same.
	s.onStatus(ctx, h2d(printer.StateFinished, red))
	if len(s.open) != 0 {
		t.Fatalf("print end must close the question")
	}
}

// Right after a restart a printer reports no slots yet: the question stays.
func TestChangedKeptWithoutSlots(t *testing.T) {
	s, h, ctx := setup(t)
	h.UpdateStatus(h2d(printer.StateIdle, unk))
	s.onStatus(ctx, h2d(printer.StateIdle, unk))
	s.onEvent(ctx, printer.Event{PrinterID: "h2d", Kind: "spool_inserted",
		Data: map[string]any{"unit": 0, "slot": 1, "rfid": false}})
	s.onStatus(ctx, h2d(printer.StateIdle))
	if len(s.open) != 1 {
		t.Fatalf("a report without slots closed the question")
	}
	// Named on the printer's screen: closed with that filament.
	named := printer.Tray{Unit: 0, Slot: 1, Type: "PLA", Color: "161616", ProfileID: "GFA01"}
	s.onStatus(ctx, h2d(printer.StateIdle, named))
	asks, _ := s.store.SpoolAsks(ctx, time.Now().Add(-time.Hour))
	if len(s.open) != 0 || len(asks) != 1 || asks[0].Answer != store.AnswerOther || asks[0].Color != "161616" {
		t.Errorf("named on the screen: open=%d %+v", len(s.open), asks)
	}
}

// A print the printer stopped itself is urgent; a finished one only waits.
func TestFailedPrintUrgent(t *testing.T) {
	s, h, ctx := setup(t)
	h.UpdateStatus(h2d(printer.StateFailed))
	h.SetBedJob("h2d", &printer.BedJob{JobID: 7, Name: "P0023_a7", Result: "failed", Since: time.Now(),
		PrinterReason: "Nozzle clog"})
	o, err := s.Overview(ctx)
	if err != nil || len(o.Tasks) == 0 || o.Tasks[0].Kind != KindBed || o.Tasks[0].Level != LevelCritical ||
		o.Tasks[0].Reason != "Nozzle clog" {
		t.Fatalf("failed: %+v, %v", o, err)
	}
	h.SetBedJob("h2d", &printer.BedJob{JobID: 8, Name: "P0023_a7", Result: "finished", Since: time.Now()})
	h.UpdateStatus(h2d(printer.StateFinished))
	o, _ = s.Overview(ctx)
	if len(o.Tasks) != 1 || o.Tasks[0].Level != LevelNotice {
		t.Fatalf("finished: %+v", o.Tasks)
	}
}

// A runout answered while the printer waits paused: the slot is named on the
// printer when the print is over, only if it still does not know the spool.
func TestRunoutNamedAfterPrint(t *testing.T) {
	s, h, ctx := setup(t)
	s.filaments["GFA19"] = presets.SystemFilament{ID: "GFA19", Name: "Bambu PLA Pure", Type: "PLA", NozzleMin: 190, NozzleMax: 240}
	set := make(chan printer.SlotSetting, 4)
	s.setSlot = func(_ context.Context, _ string, x printer.SlotSetting) error {
		set <- x
		return nil
	}
	active := pure
	active.Active = true
	report := func(st printer.Status) {
		h.UpdateStatus(st)
		s.onStatus(ctx, st)
	}
	report(h2d(printer.StatePrinting, active))
	paused := h2d(printer.StatePaused, empty)
	paused.PrintErrorText, paused.PrintError = "AMS filament ran out.", "0700_8011"
	report(paused)
	var a *store.SpoolAsk
	for _, x := range s.open {
		a = x
	}
	if a == nil {
		t.Fatal("no runout question")
	}
	report(h2d(printer.StatePaused, unk))
	if _, err := s.Answer(ctx, a.ID, Answer{Same: true}); err != nil {
		t.Fatal(err)
	}
	if len(set) != 0 {
		t.Fatalf("named during the print: %+v", <-set)
	}
	report(h2d(printer.StatePrinting, unk))
	report(h2d(printer.StateFinished, unk))
	select {
	case x := <-set:
		if x.Slot != 1 || x.Color != "A4DBE8" || x.ProfileID != "GFA19" {
			t.Fatalf("named after the print: %+v", x)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not named after the print")
	}
	// Reported again while idle: not named twice.
	report(h2d(printer.StateIdle, unk))
	select {
	case x := <-set:
		t.Fatalf("named twice: %+v", x)
	case <-time.After(100 * time.Millisecond):
	}
}

// A slot set while the printer prints is told to it when the print is over.
func TestSlotSetLater(t *testing.T) {
	s, h, ctx := setup(t)
	set := make(chan printer.SlotSetting, 4)
	s.setSlot = func(_ context.Context, _ string, x printer.SlotSetting) error {
		set <- x
		return nil
	}
	report := func(st printer.Status) {
		h.UpdateStatus(st)
		s.onStatus(ctx, st)
	}
	report(h2d(printer.StatePrinting, unk))
	s.SetLater("h2d", "PLA blue", printer.SlotSetting{Unit: 0, Slot: 1, ProfileID: "GFA01", Type: "PLA", Color: "0000FF"})
	if p := s.PendingSlots(); len(p) != 1 || p[0].Label != "PLA blue" {
		t.Fatalf("pending %+v", p)
	}
	report(h2d(printer.StatePrinting, unk))
	if len(set) != 0 {
		t.Fatal("set during the print")
	}
	report(h2d(printer.StateFinished, unk))
	select {
	case x := <-set:
		if x.Color != "0000FF" || x.Slot != 1 {
			t.Fatalf("set %+v", x)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not set after the print")
	}
	if len(s.PendingSlots()) != 0 {
		t.Fatal("still pending")
	}
}

// Slot settings waiting for their printer outlive a server restart.
func TestSlotSetLaterKept(t *testing.T) {
	s, _, ctx := setup(t)
	s.SetLater("h2d", "PLA blue", printer.SlotSetting{Unit: 0, Slot: 1, ProfileID: "GFA01", Type: "PLA", Color: "0000FF", NozzleMin: 190})
	s.SetLater("h2d", "PLA red", printer.SlotSetting{Unit: 0, Slot: 2, ProfileID: "GFA01", Type: "PLA", Color: "FF0000"})
	s.DropLater("h2d", 0, 2)

	again := New(s.log, s.hub, s.store, noDrivers{}, s.filaments)
	again.loadPending(ctx)
	p := again.PendingSlots()
	if len(p) != 1 || p[0].Label != "PLA blue" || p[0].Slot != 1 {
		t.Fatalf("pending after restart %+v", p)
	}
	if again.pendingSlots["h2d"][slotRef{0, 1, 0}].set.NozzleMin != 190 {
		t.Fatal("setting lost")
	}
}

// Right after a start the printer's first report may lack its state and
// slots: a waiting slot setting is kept until the printer says it is free.
func TestSlotSetLaterWaitsForReport(t *testing.T) {
	s, h, ctx := setup(t)
	set := make(chan printer.SlotSetting, 4)
	s.setSlot = func(_ context.Context, _ string, x printer.SlotSetting) error {
		set <- x
		return nil
	}
	s.SetLater("h2d", "PLA black", printer.SlotSetting{Unit: 0, Slot: 1, ProfileID: "GFA01", Type: "PLA", Color: "000000"})
	bare := printer.Status{ID: "h2d", Online: true, Brand: "bambu", State: printer.StateUnknown}
	h.UpdateStatus(bare)
	s.onStatus(ctx, bare)
	if len(s.PendingSlots()) != 1 {
		t.Fatal("dropped before the printer reported")
	}
	st := h2d(printer.StateIdle, unk)
	h.UpdateStatus(st)
	s.onStatus(ctx, st)
	select {
	case <-set:
	case <-time.After(2 * time.Second):
		t.Fatal("not set once free")
	}
}

// A hidden error stays hidden while the printer reports it, the next error
// shows, and the hidden one is forgotten once the printer stops reporting it.
func TestHiddenErrors(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Service{log: slog.New(slog.NewTextHandler(io.Discard, nil)), store: st}
	s.Dismiss("p1", "A")
	ps := printer.Status{ID: "p1", Errors: []printer.HMSError{{Code: "A", Level: "warning", Text: "backup spool"},
		{Code: "B", Level: "warning", Text: "other"}}}
	if r, code := errorReason(ps, s.hiddenCodes(ps)); code != "B" || r != "other" {
		t.Fatalf("got %q %q, want the other error", r, code)
	}
	ps.Errors = ps.Errors[:1]
	if r, _ := errorReason(ps, s.hiddenCodes(ps)); r != "" {
		t.Fatalf("hidden error shown: %q", r)
	}
	ps.Errors = nil
	s.hiddenCodes(ps) // dropped from one report: still hidden
	if len(s.dismissed["p1"]) != 1 {
		t.Fatal("forgotten at once")
	}
	s.dismissed["p1"]["A"] = time.Now().Add(-forgetAfter - time.Second)
	s.hiddenCodes(ps)
	if len(s.dismissed["p1"]) != 0 {
		t.Fatalf("not forgotten: %v", s.dismissed)
	}
	// Kept over a restart.
	s.Dismiss("p1", "C")
	s2 := &Service{log: s.log, store: st}
	s2.loadDismissed(context.Background())
	if _, ok := s2.dismissed["p1"]["C"]; !ok {
		t.Fatalf("not loaded: %v", s2.dismissed)
	}
}

// A question about a spool put in during a print outlives a server restart:
// the first report may not say yet that the printer prints.
func TestSpoolQuestionKeptOverRestart(t *testing.T) {
	s, _, ctx := setup(t)
	s.add(ctx, &store.SpoolAsk{PrinterID: "h2d", Unit: 0, Slot: 1, JobID: 7, Reason: ReasonChanged,
		CreatedAt: time.Now(), PrevType: "PLA", PrevColor: "000000"})

	h := hub.New(s.log, nil)
	h.Register(printer.Config{ID: "h2d", Label: "3"})
	again := New(s.log, h, s.store, noDrivers{}, s.filaments)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { again.Run(run); close(done) }()
	time.Sleep(200 * time.Millisecond)
	stop()
	<-done
	see := func(state printer.State, trays ...printer.Tray) {
		h.UpdateStatus(printer.Status{ID: "h2d", Online: true, Brand: "bambu", State: state, Trays: trays})
		st, _ := h.Get("h2d")
		again.onStatus(ctx, st)
	}
	old := printer.Tray{Unit: 0, Slot: 1, Type: "PLA", Color: "000000"}
	see(printer.StateUnknown)
	see(printer.StatePrinting, old)
	see(printer.StatePrinting, old)
	if len(again.open) != 1 {
		t.Fatal("the question was closed")
	}
	see(printer.StateFinished, old)
	if len(again.open) != 0 {
		t.Fatal("still open after the print")
	}
}
