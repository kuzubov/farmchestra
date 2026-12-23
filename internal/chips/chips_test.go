package chips

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// ams is a printer whose AMS finds a chip in slot 1 only.
type ams struct {
	h     *hub.Hub
	mu    sync.Mutex
	st    printer.Status
	reads []Slot
}

func (a *ams) ID() string                              { return a.st.ID }
func (a *ams) Run(context.Context, printer.Sink) error { return nil }
func (a *ams) ReadsAtStart(unit int) bool              { return unit == 16 }

func (a *ams) set(f func(*printer.Status)) {
	a.mu.Lock()
	a.st.Trays = append([]printer.Tray(nil), a.st.Trays...)
	f(&a.st)
	st := a.st
	a.mu.Unlock()
	a.h.UpdateStatus(st)
}

func (a *ams) ReadChip(_ context.Context, unit, slot int) error {
	a.mu.Lock()
	a.reads = append(a.reads, Slot{unit, slot})
	a.mu.Unlock()
	mark := func(f func(*printer.Tray)) {
		a.set(func(st *printer.Status) {
			for i := range st.Trays {
				if st.Trays[i].Unit == unit && st.Trays[i].Slot == slot {
					f(&st.Trays[i])
				}
			}
		})
	}
	mark(func(t *printer.Tray) { t.Reading = true })
	time.AfterFunc(30*time.Millisecond, func() {
		mark(func(t *printer.Tray) {
			t.Reading = false
		})
	})
	// The tag comes a moment after the reading ended, as on an H2D.
	time.AfterFunc(60*time.Millisecond, func() {
		mark(func(t *printer.Tray) {
			if slot == 1 {
				t.RFID, t.SpoolUUID, t.Color = true, "S1", "F7CED7"
			}
		})
	})
	return nil
}

func (a *ams) got() []Slot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Slot(nil), a.reads...)
}

type one struct{ d printer.Driver }

func (o one) Driver(string) (printer.Driver, bool) { return o.d, true }

func setup(t *testing.T) (*Manager, *ams) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.New(log, nil)
	c := printer.Config{ID: "p", Label: "1", Brand: "bambu"}
	h.Register(c)
	st := printer.NewStatus(c)
	st.Online, st.State = true, printer.StateIdle
	st.Trays = []printer.Tray{{Unit: 0, Slot: 0, Type: "PLA"}, {Unit: 0, Slot: 1, Type: "PLA"}, {Unit: 0, Slot: 2, Empty: true},
		{Unit: 16, Slot: 0, Type: "PLA"}, {Unit: -1, Slot: 0, Type: "PLA"}}
	a := &ams{h: h, st: st}
	m := New(log, h, nil, one{a})
	m.settle, m.after, m.poll, m.linger = 0, 0, 5*time.Millisecond, 60*time.Millisecond
	h.UpdateStatus(st)
	return m, a
}

// work ticks until nothing is left to read.
func work(t *testing.T, m *Manager) {
	t.Helper()
	for i := 0; i < 200; i++ {
		m.tick(context.Background(), time.Now())
		if !m.Pending("p") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("chips still to read")
}

func TestReadByHand(t *testing.T) {
	m, a := setup(t)
	ctx := context.Background()
	tr, err := m.Read(ctx, "p", Slot{0, 1})
	if err != nil || !tr.RFID || tr.SpoolUUID != "S1" || tr.Reading {
		t.Fatalf("chip: %+v %v", tr, err)
	}
	if tr, err = m.Read(ctx, "p", Slot{0, 0}); err != nil || tr.RFID {
		t.Fatalf("no chip: %+v %v", tr, err)
	}
	if _, err = m.Read(ctx, "p", Slot{0, 2}); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty slot: %v", err)
	}
	if _, err = m.Read(ctx, "p", Slot{3, 0}); !errors.Is(err, ErrNoSlot) {
		t.Errorf("no slot: %v", err)
	}
	a.set(func(st *printer.Status) { st.Trays[0].Active = true })
	if _, err = m.Read(ctx, "p", Slot{0, 1}); !errors.Is(err, ErrLoaded) {
		t.Errorf("loaded: %v", err)
	}
	a.set(func(st *printer.Status) { st.State = printer.StatePrinting })
	if _, err = m.Read(ctx, "p", Slot{0, 1}); !errors.Is(err, ErrBusy) {
		t.Errorf("printing: %v", err)
	}
	if n := len(a.got()); n != 2 {
		t.Errorf("%d commands sent, want 2", n)
	}
}

func TestSwitchedOn(t *testing.T) {
	m, a := setup(t)
	now := time.Now()
	on, _ := m.hub.Get("p")
	off := on
	off.Online = false

	// The farm's first look at a printer that is on is no power-on, a short
	// gap in the connection is none either.
	m.onStatus(on, now)
	m.onStatus(off, now.Add(time.Second))
	m.onStatus(on, now.Add(7*time.Second))
	work(t, m)
	if len(a.got()) != 0 {
		t.Fatalf("read after a short gap: %v", a.got())
	}
	// Silent for half a minute, seen as offline only at its end (an H2D).
	m.onStatus(off, now.Add(35*time.Second))
	m.onStatus(on, now.Add(40*time.Second))
	m.tick(context.Background(), now.Add(41*time.Second))
	work(t, m)
	if g := a.got(); len(g) != 2 || g[0] != (Slot{0, 0}) || g[1] != (Slot{0, 1}) {
		t.Fatalf("read %v, want both spools of the AMS 2 and none of the AMS Lite", g)
	}
}

func TestFarmRestart(t *testing.T) {
	m, _ := setup(t)
	now := time.Now()
	on, _ := m.hub.Get("p")
	m.seen["p"], m.restored["p"] = now.Add(-time.Minute), true
	m.onStatus(on, now)
	if m.Pending("p") {
		t.Error("a restart of the farm counts as a power-on")
	}
	m.online["p"] = false
	m.seen["p"], m.restored["p"] = now.Add(-time.Hour), true
	m.onStatus(on, now)
	if !m.Pending("p") {
		t.Error("an hour without the farm: the spools may have been swapped")
	}
}

func TestSpoolPutInDuringPrint(t *testing.T) {
	m, a := setup(t)
	ev := func(st printer.State) printer.Event {
		return printer.Event{PrinterID: "p", Kind: "spool_inserted", Data: map[string]any{"unit": 0, "slot": 1, "state": st}}
	}
	if m.onEvent(ev(printer.StateIdle)) {
		t.Error("an idle AMS reads the chip itself")
	}
	a.set(func(st *printer.Status) { st.State = printer.StatePrinting; st.Trays[1].Active = true })
	if !m.onEvent(ev(printer.StatePrinting)) {
		t.Fatal("not noted")
	}
	ctx := context.Background()
	m.tick(ctx, time.Now())
	a.set(func(st *printer.Status) { st.State = printer.StateFinished })
	m.tick(ctx, time.Now()) // still loaded
	if len(a.got()) != 0 || !m.Pending("p") {
		t.Fatalf("read during the print or with filament loaded: %v", a.got())
	}
	a.set(func(st *printer.Status) { st.Trays[1].Active = false })
	busy := true
	m.Busy = func(string) bool { return busy }
	m.tick(ctx, time.Now())
	if len(a.got()) != 0 {
		t.Fatal("read while the farm sends a print")
	}
	busy = false
	work(t, m)
	if g := a.got(); len(g) != 1 || g[0] != (Slot{0, 1}) {
		t.Fatalf("read %v", g)
	}
}
