package spools

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// calmed waits until slots told to be cleared are done.
func (f *farm) calmed(id string) {
	f.t.Helper()
	for i := 0; i < 200; i++ {
		f.s.mu.Lock()
		busy := f.s.printers[id].clearing
		f.s.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.t.Fatal("still clearing the slots")
}

func (a *ams) want(t *testing.T, slots ...int) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Equal(a.cleared, slots) {
		t.Fatalf("cleared %v, want %v", a.cleared, slots)
	}
}

func (f *farm) seen(id string, state printer.State, trays ...printer.Tray) {
	f.t.Helper()
	f.see(id, state, 50, nil, trays...)
	f.calmed(id)
}

func (f *farm) unsure(id string, i int) bool {
	st, _ := f.h.Get(id)
	return st.Trays[i].Unverified
}

func (f *farm) restart(a *ams) {
	again := New(f.s.log, f.h, f.st)
	again.now = f.s.now
	again.Load(f.ctx)
	again.UseSlots(a)
	f.s = again
}

// The owner's case: the spools ran out in leftovers mode, the mode was ended
// with empty slots, the printer was off while others went in, and the AMS gave
// them all the made-up colour.
func TestForgetAfterLeftovers(t *testing.T) {
	f := setup(t)
	f.now = time.Now().Add(time.Hour) // after the slots were named
	a := &ams{told: map[int]string{}}
	f.s.UseSlots(a)
	idle, pr := printer.StateIdle, printer.StatePrinting
	f.seen("h2", idle, plain(0), plain(1))
	red, yellow := col("FF0000"), col("FFFF00")
	if err := f.s.StartLeftovers(f.ctx, "h2", "PLA", fake, "GFL99", []SlotContent{{Slot: 0, Filament: &red}, {Slot: 1, Filament: &yellow}}, nil); err != nil {
		t.Fatal(err)
	}
	f.settled("h2")
	f.seen("h2", pr, on(faked(0)), faked(1))
	f.seen("h2", pr, none(0), on(faked(1)))
	f.seen("h2", printer.StateFinished, none(0), none(1))
	if err := f.s.EndLeftovers(f.ctx, "h2"); err != nil {
		t.Fatal(err)
	}
	f.settled("h2")
	f.h.UpdateStatus(printer.Status{ID: "h2"})
	f.s.onStatus(f.ctx, printer.Status{ID: "h2"})
	f.restart(a)

	// On again: not read yet, then the AMS gives the old colour back.
	blank := printer.Tray{Slot: 1, Unidentified: true}
	reading := faked(0)
	reading.Reading = true
	f.seen("h2", idle, reading, blank)
	f.seen("h2", idle, reading, blank)
	a.want(t)
	f.seen("h2", idle, faked(0), faked(1))
	if !f.unsure("h2", 0) || !f.unsure("h2", 1) {
		t.Fatal("shown as sure")
	}
	f.seen("h2", idle, faked(0), faked(1))
	f.seen("h2", idle, faked(0), faked(1))
	a.want(t, 0, 1)
	// Said on the printer's screen: known, and not cleared again.
	u := printer.Tray{Slot: 0, Unidentified: true}
	f.seen("h2", idle, u, blank)
	f.seen("h2", idle, plain(0), blank)
	f.seen("h2", idle, plain(0), blank)
	f.seen("h2", idle, plain(0), blank)
	a.want(t, 0, 1)
	if f.unsure("h2", 0) {
		t.Fatal("named, but not sure")
	}
}

func TestForgetOut(t *testing.T) {
	idle, pr := printer.StateIdle, printer.StatePrinting
	start := func(t *testing.T) (*farm, *ams) {
		f, a := setup(t), &ams{told: map[int]string{}}
		f.s.UseSlots(a)
		f.seen("h2", idle, plain(0))
		return f, a
	}
	rest := func(f *farm, tr printer.Tray) {
		for range 3 {
			f.seen("h2", idle, tr)
		}
	}
	t.Run("back at once", func(t *testing.T) {
		f, a := start(t)
		f.seen("h2", idle, none(0))
		f.now = f.now.Add(-55 * time.Second) // back after 5 s
		rest(f, plain(0))
		a.want(t)
	})
	t.Run("out for long", func(t *testing.T) {
		f, a := start(t)
		f.seen("h2", idle, none(0))
		rest(f, plain(0))
		a.want(t, 0)
	})
	t.Run("empty when switched on", func(t *testing.T) {
		f, a := start(t)
		off := printer.Status{ID: "h2"}
		f.h.UpdateStatus(off)
		f.s.onStatus(f.ctx, off)
		f.seen("h2", idle, none(0))
		f.now = f.now.Add(-55 * time.Second) // a spool 5 s later
		rest(f, plain(0))
		a.want(t, 0)
	})
	t.Run("as an H2D reads it", func(t *testing.T) {
		f, a := start(t)
		for range 3 {
			f.seen("h2", idle, none(0))
		}
		sec := func(n int, tr printer.Tray) {
			f.now = f.now.Add(time.Duration(n)*time.Second - time.Minute)
			f.seen("h2", idle, tr)
		}
		blank := printer.Tray{Slot: 0, Unidentified: true}
		reading := blank
		reading.Reading = true
		sec(5, blank)
		sec(1, reading)
		sec(20, reading)
		sec(1, blank)
		sec(1, plain(0))
		a.want(t)
		if !f.unsure("h2", 0) {
			t.Fatal("the old description counts as sure")
		}
		sec(10, plain(0))
		sec(10, plain(0))
		a.want(t, 0)
	})
	t.Run("a CFS gives it back late", func(t *testing.T) {
		f, a := setup(t), &ams{told: map[int]string{}}
		f.s.UseSlots(a)
		sec := func(n int, tr printer.Tray) {
			f.now = f.now.Add(time.Duration(n)*time.Second - time.Minute)
			f.seen("k2", idle, tr)
		}
		blank := printer.Tray{Slot: 0, Unidentified: true}
		f.seen("k2", idle, plain(0))
		f.seen("k2", idle, none(0))
		f.restart(a)
		f.seen("k2", idle, none(0))
		sec(20, blank)
		sec(20, blank)
		sec(17, blank)
		a.want(t)
		sec(1, plain(0))
		a.want(t, 0)
		if !f.unsure("k2", 0) {
			t.Fatal("the old description counts as a name")
		}
		sec(20, blank)
		sec(20, plain(0)) // now it is a person
		for range 3 {
			f.seen("k2", idle, plain(0))
		}
		a.want(t, 0)

		// Another colour while the slot is blank: a person, too.
		f.seen("k2", idle, none(0))
		sec(20, blank)
		sec(20, blank)
		red := plain(0)
		red.Color = "FF0000"
		for range 3 {
			f.seen("k2", idle, red)
		}
		a.want(t, 0)
	})
	t.Run("chip", func(t *testing.T) {
		f, a := start(t)
		f.seen("h2", idle, none(0))
		rest(f, chip(0, "A", 100))
		a.want(t)
	})
	t.Run("chip still to read", func(t *testing.T) {
		f, a := start(t)
		a.pending = true
		f.seen("h2", idle, none(0))
		rest(f, plain(0))
		a.want(t)
		a.pending = false
		rest(f, plain(0))
		a.want(t, 0)
	})
	t.Run("named in the farm", func(t *testing.T) {
		f, a := start(t)
		f.seen("h2", idle, none(0))
		f.seen("h2", pr, plain(0))
		f.h.NoteSlotNamed("h2", 0, 0)
		f.seen("h2", pr, plain(0))
		f.restart(a)
		rest(f, plain(0))
		a.want(t)
	})
	t.Run("not during a print", func(t *testing.T) {
		f, a := start(t)
		f.seen("h2", pr, plain(0))
		f.seen("h2", pr, none(0))
		f.seen("h2", pr, plain(0))
		f.seen("h2", pr, plain(0))
		a.want(t)
		rest(f, plain(0))
		a.want(t, 0)
	})
	t.Run("ran out, another in at once", func(t *testing.T) {
		f, a := start(t)
		f.seen("h2", pr, on(plain(0)))
		f.seen("h2", pr, none(0))
		f.now = f.now.Add(-55 * time.Second)
		f.seen("h2", pr, plain(0))
		f.see("h2", pr, 60, []string{"0700_2000_0003_0001"}, plain(0))
		rest(f, plain(0))
		a.want(t, 0)
	})
	t.Run("confirmed too late", func(t *testing.T) {
		f, a := start(t)
		a.fail = printer.ErrNoAck
		f.seen("h2", idle, none(0))
		f.seen("h2", idle, plain(0))
		f.seen("h2", idle, plain(0))
		blank := printer.Tray{Slot: 0, Unidentified: true}
		rest(f, blank)
		rest(f, plain(0)) // on the printer's screen
		a.want(t, 0)
		if f.unsure("h2", 0) {
			t.Fatal("named, but not sure")
		}
	})
	t.Run("refused", func(t *testing.T) {
		f, a := start(t)
		a.fail = errors.New("fail")
		f.seen("h2", idle, none(0))
		for range 5 {
			rest(f, plain(0))
		}
		a.want(t, 0, 0, 0)
		if !f.unsure("h2", 0) {
			t.Fatal("shown as sure")
		}
	})
}

// Leftovers nobody named do not keep the made-up colour after the mode.
func TestForgetFakeColour(t *testing.T) {
	f := setup(t)
	f.now = time.Now().Add(time.Hour) // after the slots were named
	a := &ams{told: map[int]string{}}
	f.s.UseSlots(a)
	idle := printer.StateIdle
	f.seen("h2", idle, plain(0), plain(1))
	anyOne, red := col("-"), col("FF0000")
	if err := f.s.StartLeftovers(f.ctx, "h2", "PLA", fake, "GFL99", []SlotContent{{Slot: 0, Filament: &anyOne}, {Slot: 1, Filament: &red}}, nil); err != nil {
		t.Fatal(err)
	}
	f.settled("h2")
	f.seen("h2", idle, faked(0), faked(1))
	if err := f.s.EndLeftovers(f.ctx, "h2"); err != nil {
		t.Fatal(err)
	}
	f.settled("h2")
	real := plain(1)
	real.Color = "FF0000"
	for range 4 {
		f.seen("h2", idle, faked(0), real)
	}
	a.want(t, 0)
	if a.told[1] != "FF0000" {
		t.Fatalf("told %v", a.told)
	}
}
