package spools

import (
	"context"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

type farm struct {
	t   *testing.T
	ctx context.Context
	s   *Service
	h   *hub.Hub
	st  *store.Store
	now time.Time
}

func setup(t *testing.T) *farm {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.New(log, nil)
	for _, id := range []string{"h2", "k2", "a2l"} {
		h.Register(printer.Config{ID: id, Label: id})
	}
	f := &farm{t: t, ctx: context.Background(), h: h, st: st, now: time.Now().Add(-10 * time.Hour)}
	f.s = New(log, h, st)
	f.s.now = func() time.Time { return f.now }
	return f
}

func (f *farm) see(id string, state printer.State, progress int, codes []string, trays ...printer.Tray) {
	f.t.Helper()
	f.now = f.now.Add(time.Minute)
	s := printer.Status{ID: id, Online: true, Brand: "bambu", State: state, Progress: progress, ErrorsKnown: true, Trays: trays}
	switch id {
	case "k2":
		s.Brand, s.AMS = "klipper", []printer.AMSUnit{{Name: "CFS"}}
	case "a2l":
		s.AMS = []printer.AMSUnit{{ID: 16, Name: "AMS Lite"}}
	default:
		s.AMS = []printer.AMSUnit{{Name: "AMS 2 Pro"}}
	}
	for _, c := range codes {
		s.Errors = append(s.Errors, printer.HMSError{Code: c})
	}
	f.h.UpdateStatus(s)
	got, _ := f.h.Get(id)
	f.s.onStatus(f.ctx, got)
}

// begin starts a print of so many grams from a slot.
func (f *farm) begin(id string, grams float64, t printer.Tray) int64 {
	f.t.Helper()
	j := &store.Job{PrinterID: id, Name: "job", StartedAt: f.now.Add(time.Second)}
	if err := f.st.StartJob(f.ctx, j); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.SetJobPlan(f.ctx, j.ID, store.JobPlan{Filaments: []store.JobFilament{{Filament: 1, Type: t.Type, EstG: grams,
		EstM: 1, Unit: t.Unit, Slot: t.Slot, Spool: t.SpoolUUID}}}); err != nil {
		f.t.Fatal(err)
	}
	return j.ID
}

func (f *farm) finish(id string, job int64, grams float64) {
	f.t.Helper()
	if err := f.st.EndJob(f.ctx, job, "finished", "", f.now); err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.SetJobOutcome(f.ctx, job, 0, -1, 100, []store.JobFilament{{Filament: 1, UsedG: grams, UsedSource: store.UsedSlicer}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *farm) spool(uuid string) Info {
	f.t.Helper()
	l, err := f.s.List(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, x := range l.Spools {
		if x.UUID == uuid {
			return x
		}
	}
	f.t.Fatalf("no spool %s in %+v", uuid, l.Spools)
	return Info{}
}

func (f *farm) wantLeft(uuid string, g int) {
	f.t.Helper()
	if x := f.spool(uuid); x.LeftG == nil || *x.LeftG != g {
		n := -1
		if x.LeftG != nil {
			n = *x.LeftG
		}
		f.t.Fatalf("%s: %d g left, want %d (%+v)", uuid, n, g, x.Spool)
	}
}

func chip(slot int, uuid string, pct int) printer.Tray {
	t := printer.Tray{Slot: slot, Type: "PLA", Color: "000000", RFID: true, SpoolUUID: uuid, WeightG: 1000, RemainPct: pct, RemainG: -1}
	if pct >= 0 {
		t.RemainG = pct * 10
	}
	return t
}

func plain(slot int) printer.Tray {
	return printer.Tray{Slot: slot, Type: "PLA", Color: "000000", RemainPct: -1, RemainG: -1}
}

func none(slot int) printer.Tray {
	return printer.Tray{Slot: slot, Empty: true, RemainPct: -1, RemainG: -1}
}

func on(t printer.Tray) printer.Tray { t.Active = true; return t }

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

// The count follows the spool from printer to printer.
func TestCountFollowsSpool(t *testing.T) {
	f := setup(t)
	idle := printer.StateIdle
	f.see("h2", idle, 0, nil, chip(0, "A", -1))
	f.wantLeft("A", 1000)                       // what the chip says, before anything is measured
	f.see("h2", idle, 0, nil, chip(0, "A", 90)) // about full: a rough measure
	if x := f.spool("A"); x.StartSrc != store.SpoolFull || !x.Here {
		t.Fatalf("%+v", x)
	}
	f.wantLeft("A", 1000)
	j := f.begin("h2", 200, chip(0, "A", 100))
	f.see("h2", printer.StatePrinting, 50, nil, on(chip(0, "A", 100)))
	f.wantLeft("A", 900) // while it prints
	f.finish("h2", j, 200)
	f.see("h2", idle, 0, nil, chip(0, "A", 60)) // the printer's own reading does not replace the count
	f.wantLeft("A", 800)
	st, _ := f.h.Get("h2")
	if sp := st.Trays[0].Spool; sp == nil || sp.LeftG == nil || *sp.LeftG != 800 {
		t.Fatalf("the slot does not show it: %+v", sp)
	}
	f.see("h2", idle, 0, nil, none(0))
	if x := f.spool("A"); x.Here {
		t.Fatal("still in the slot")
	}
	lite := chip(0, "A", 100) // an AMS Lite says 100 % for any spool
	lite.Unit = 16
	f.see("a2l", idle, 0, nil, lite)
	f.wantLeft("A", 800)
	if x := f.spool("A"); x.PrinterID != "a2l" || x.PrinterG != 600 {
		t.Fatalf("place or reading: %+v", x)
	}
}

// A spool first seen half used counts as new, but the farm says it doubts it.
func TestUsedBefore(t *testing.T) {
	f := setup(t)
	lite := chip(1, "B", 100)
	lite.Unit = 16
	f.see("a2l", printer.StateIdle, 0, nil, lite)
	if x := f.spool("B"); x.StartSrc != store.SpoolFull || x.LeftG == nil || *x.LeftG != 1000 {
		t.Fatalf("%+v", x)
	}
	f.see("a2l", printer.StateIdle, 0, nil, none(1))
	f.see("h2", printer.StateIdle, 0, nil, chip(1, "B", 13))
	if x := f.spool("B"); x.StartSrc != store.SpoolGuess || *x.LeftG != 1000 || x.PrinterG != 130 {
		t.Fatalf("%+v", x)
	}
	if err := f.s.Edit(f.ctx, "B", Change{New: true}); err != nil {
		t.Fatal(err)
	}
	f.see("h2", printer.StateIdle, 0, nil, chip(1, "B", 12))
	if x := f.spool("B"); x.StartSrc != store.SpoolFull {
		t.Fatalf("asked again: %+v", x)
	}
}

// As seen on an H2S: the slot goes empty, a new spool is put in, minutes later
// the printer reports the end of the old one.
func TestRunoutAfterNewSpoolIsIn(t *testing.T) {
	f := setup(t)
	pr := printer.StatePrinting
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 100))
	j := f.begin("h2", 1200, chip(0, "A", 100))
	f.see("h2", pr, 10, nil, on(chip(0, "A", 100)))
	f.see("h2", pr, 78, nil, on(none(0)))
	f.see("h2", pr, 79, nil, on(plain(0)))
	f.see("h2", pr, 80, []string{"0700_2000_0003_0001"}, on(plain(0)))
	f.see("h2", pr, 81, []string{"0700_2000_0003_0002"}, on(plain(0)))
	f.see("h2", pr, 82, []string{"0700_2000_0003_0001"}, on(plain(0)))
	runouts, _ := f.st.SpoolRunouts(f.ctx)
	if len(runouts) != 1 || runouts[0].Spool != "A" || !near(runouts[0].CountedG, 948) || runouts[0].StartG != 1000 {
		t.Fatalf("runouts %+v", runouts)
	}
	f.wantLeft("A", 0)
	f.finish("h2", j, 1200)
	uses, _ := f.st.SpoolUses(f.ctx, "A")
	if len(uses) != 1 || !near(uses[0].Grams, 960) { // until the printer said so, at 80 %
		t.Fatalf("uses %+v", uses)
	}
	// Taken out and put in again: it is empty, unless a person says it is not.
	f.see("h2", printer.StateIdle, 0, nil, none(0))
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 5))
	if x := f.spool("A"); x.EmptiedAt.IsZero() || !x.Here {
		t.Fatalf("%+v", x)
	}
	no := false
	if err := f.s.Edit(f.ctx, "A", Change{Empty: &no}); err != nil {
		t.Fatal(err)
	}
	f.wantLeft("A", 40)
	if runouts, _ = f.st.SpoolRunouts(f.ctx); len(runouts) != 0 {
		t.Fatal("the runout that was none stays")
	}
}

// The AMS goes on with the linked spool; its chip is read only after the print.
func TestSwitch(t *testing.T) {
	f := setup(t)
	pr := printer.StatePrinting
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 30), none(1))
	j := f.begin("h2", 1000, chip(0, "A", 30))
	f.see("h2", pr, 5, nil, on(chip(0, "A", 30)), none(1))
	f.see("h2", pr, 10, nil, on(chip(0, "A", 30)), plain(1)) // put in during the print: not read
	f.see("h2", pr, 28, nil, on(none(0)), plain(1))
	f.see("h2", pr, 30, []string{"0700_2000_0003_0001"}, none(0), plain(1))
	f.see("h2", pr, 30, []string{"0700_2000_0003_0002"}, none(0), on(plain(1)))
	f.see("h2", pr, 60, []string{"0700_2000_0003_0002"}, none(0), on(plain(1)))
	f.finish("h2", j, 1000)
	f.see("h2", printer.StateFinished, 100, nil, none(0), plain(1))
	f.see("h2", printer.StateFinished, 100, nil, none(0), chip(1, "B", 25))
	a, _ := f.st.SpoolUses(f.ctx, "A")
	b, _ := f.st.SpoolUses(f.ctx, "B")
	if len(a) != 1 || !near(a[0].Grams, 300) || len(b) != 1 || !near(b[0].Grams, 700) {
		t.Fatalf("A %+v B %+v", a, b)
	}
	f.wantLeft("A", 0)
	f.wantLeft("B", 300) // from the chip, with what it gave before the chip was read
	if l, _ := f.st.SpoolRunouts(f.ctx); len(l) != 1 {
		t.Fatalf("runouts %+v", l)
	}
}

// A print sent past the farm has no parts to book; its spools still end, also
// when the printer sends no message about it.
func TestSwitchDirectPrint(t *testing.T) {
	f := setup(t)
	pr := printer.StatePrinting
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 1), plain(1))
	if err := f.st.StartJob(f.ctx, &store.Job{PrinterID: "h2", Name: "direct", StartedAt: f.now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	f.see("h2", pr, 5, nil, on(chip(0, "A", 1)), plain(1))
	f.see("h2", pr, 10, nil, on(none(0)), plain(1))
	if l, _ := f.st.SpoolRunouts(f.ctx); len(l) != 0 {
		t.Fatalf("too early: %+v", l)
	}
	f.see("h2", pr, 12, nil, none(0), on(plain(1)))
	f.see("h2", pr, 13, []string{"0700_2000_0003_0002"}, none(0), on(plain(1)))
	if l, _ := f.st.SpoolRunouts(f.ctx); len(l) != 1 || l[0].Spool != "A" {
		t.Fatalf("runouts %+v", l)
	}
	f.wantLeft("A", 0)
}

// A spool changed by hand in a pause did not run out.
func TestChangedByHand(t *testing.T) {
	f := setup(t)
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 50))
	j := f.begin("h2", 100, chip(0, "A", 50))
	f.see("h2", printer.StatePrinting, 20, nil, on(chip(0, "A", 50)))
	f.see("h2", printer.StatePaused, 40, nil, none(0))
	f.see("h2", printer.StatePaused, 40, nil, plain(0))
	f.see("h2", printer.StatePrinting, 41, nil, on(plain(0)))
	f.finish("h2", j, 100)
	f.wantLeft("A", 960)
	if l, _ := f.st.SpoolRunouts(f.ctx); len(l) != 0 {
		t.Fatalf("runouts %+v", l)
	}
}

// A creality CFS cannot read the id: a person picks the spool.
func TestPick(t *testing.T) {
	f := setup(t)
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 100))
	f.see("k2", printer.StateIdle, 0, nil, none(0), plain(1))
	if err := f.s.Pick(f.ctx, "k2", 0, 1, 0, "A"); err != ErrInUse {
		t.Fatalf("in the other printer: %v", err)
	}
	f.see("h2", printer.StateIdle, 0, nil, none(0))
	j := f.begin("k2", 100, plain(1))
	f.finish("k2", j, 100)
	if err := f.s.Pick(f.ctx, "k2", 0, 0, 0, "A"); err != ErrEmpty {
		t.Fatalf("empty slot: %v", err)
	}
	if err := f.s.Pick(f.ctx, "k2", 0, 1, 0, "A"); err != nil {
		t.Fatal(err)
	}
	f.wantLeft("A", 900) // with the print made since it was put in
	st, _ := f.h.Get("k2")
	if sp := st.Trays[1].Spool; sp == nil || !sp.Picked || *sp.LeftG != 900 {
		t.Fatalf("%+v", sp)
	}
	if err := f.s.Pick(f.ctx, "k2", 0, 1, 0, ""); err != nil {
		t.Fatal(err)
	}
	f.wantLeft("A", 1000)
	if err := f.s.Pick(f.ctx, "k2", 0, 1, 0, "A"); err != nil {
		t.Fatal(err)
	}
	// After a restart it is known still; out of the slot the choice is over.
	again := New(f.s.log, f.h, f.st)
	again.now = f.s.now
	again.Load(f.ctx)
	f.s = again
	f.see("k2", printer.StateIdle, 0, nil, none(0), plain(1))
	if x := f.spool("A"); !x.Here || !x.Picked {
		t.Fatalf("after a restart: %+v", x)
	}
	f.see("k2", printer.StateIdle, 0, nil, none(0), none(1))
	f.see("k2", printer.StateIdle, 0, nil, none(0), plain(1))
	if x := f.spool("A"); x.Here {
		t.Fatalf("still picked: %+v", x)
	}
}

// A person weighs a spool during a print.
func TestWeighed(t *testing.T) {
	f := setup(t)
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 50))
	j := f.begin("h2", 100, chip(0, "A", 50))
	f.see("h2", printer.StatePrinting, 50, nil, on(chip(0, "A", 50)))
	g := 400.0
	if err := f.s.Edit(f.ctx, "A", Change{LeftG: &g}); err != nil {
		t.Fatal(err)
	}
	f.wantLeft("A", 400)
	f.finish("h2", j, 100)
	f.wantLeft("A", 350)
}

// A person throws a spool away before its end.
func TestWriteOff(t *testing.T) {
	f := setup(t)
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 100))
	j := f.begin("h2", 950, chip(0, "A", 100))
	f.finish("h2", j, 950)
	yes, over := true, 20.0
	if err := f.s.Edit(f.ctx, "A", Change{Empty: &yes, OverG: &over}); err != nil {
		t.Fatal(err)
	}
	f.wantLeft("A", 0)
	l, _ := f.st.SpoolRunouts(f.ctx)
	if len(l) != 1 || !l[0].ByPerson || l[0].OverG != 20 || !near(l[0].CountedG, 950) || l[0].StartG != 1000 || l[0].Type != "PLA" {
		t.Fatalf("%+v", l)
	}
	// Its end reported by the printer later is no second one.
	f.see("h2", printer.StatePrinting, 10, nil, on(chip(0, "A", 100)))
	f.see("h2", printer.StatePrinting, 11, []string{"0700_2000_0003_0001"}, on(none(0)))
	if l, _ = f.st.SpoolRunouts(f.ctx); len(l) != 1 {
		t.Fatalf("%+v", l)
	}
	no := false
	if err := f.s.Edit(f.ctx, "A", Change{Empty: &no}); err != nil {
		t.Fatal(err)
	}
	f.wantLeft("A", 50)
	if l, _ = f.st.SpoolRunouts(f.ctx); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestLearn(t *testing.T) {
	r := func(start, counted float64, src string) store.SpoolRunout {
		return store.SpoolRunout{StartG: start, CountedG: counted, StartSrc: src}
	}
	two := []store.SpoolRunout{r(1000, 950, store.SpoolFull), r(1000, 900, store.SpoolFull)}
	if f := learn(two); f.K != 1 || f.Spools != 2 {
		t.Fatalf("%+v", f)
	}
	all := append(two, r(1000, 960, store.SpoolPerson), r(1000, 300, store.SpoolFull), r(1000, 800, store.SpoolGuess), r(100, 90, store.SpoolFull))
	off := r(1000, 700, store.SpoolFull)
	off.ByPerson, off.OverG = true, -1 // nobody said what was left
	all = append(all, off)
	if f := learn(all); f.Spools != 3 || !near(f.K, 1000.0/950) {
		t.Fatalf("%+v", f)
	}
}

// As seen on an H2S (2026-12-28): the runout message at a colour change while
// the spool stays in its slot and feeds later prints.
func TestRunoutMessageWithSpoolIn(t *testing.T) {
	f := setup(t)
	pr := printer.StatePrinting
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 100), plain(1))
	f.begin("h2", 200, chip(0, "A", 100))
	f.see("h2", pr, 92, nil, on(chip(0, "A", 100)), plain(1))
	f.see("h2", pr, 93, []string{"0700_2000_0003_0001"}, on(chip(0, "A", 100)), plain(1))
	f.see("h2", pr, 94, nil, chip(0, "A", 100), on(plain(1)))
	if runouts, _ := f.st.SpoolRunouts(f.ctx); len(runouts) != 0 {
		t.Fatalf("runouts %+v", runouts)
	}
}
