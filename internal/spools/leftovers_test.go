package spools

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// ams is a printer's AMS that believes what it is told, as the A2L did.
type ams struct {
	mu   sync.Mutex
	told map[int]string
	read []int

	cleared []int
	pending bool
	fail    error
}

func (a *ams) SetSlotAs(_ context.Context, _ string, _, slot int, _, _, color string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.told[slot] = color
	return nil
}
func (a *ams) ReadSlot(_ context.Context, _ string, _, slot int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.read = append(a.read, slot)
	return nil
}
func (a *ams) SlotsBusy(string) bool    { return false }
func (a *ams) ChipsPending(string) bool { return a.pending }
func (a *ams) ClearSlot(_ context.Context, _ string, _, slot int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleared = append(a.cleared, slot)
	return a.fail
}

func (f *farm) settled(id string) {
	f.t.Helper()
	for i := 0; i < 200; i++ {
		f.s.mu.Lock()
		r := f.s.printers[id].Run
		busy := r != nil && r.setting
		f.s.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.t.Fatal("still setting the slots")
}

const fake = "FF00FF"

func faked(slot int) printer.Tray {
	t := plain(slot)
	t.Color, t.ProfileID, t.Linked = fake, "GFL99", 1
	return t
}

func col(c string) Filament { return Filament{Type: "PLA", Color: c, Name: c} }

func (f *farm) view(id string) View {
	f.t.Helper()
	for _, v := range f.s.Leftovers() {
		if v.PrinterID == id {
			return v
		}
	}
	f.t.Fatal("the mode is off")
	return View{}
}

// Four spools in the AMS and two more to follow, as the owner prints striped
// boxes.
func TestLeftovers(t *testing.T) {
	f := setup(t)
	a := &ams{told: map[int]string{}}
	f.s.UseSlots(a)
	idle, pr := printer.StateIdle, printer.StatePrinting
	f.see("h2", idle, 0, nil, chip(0, "A", 5), plain(1), plain(2), none(3))
	yellow, red, any := col("FFFF00"), col("FF0000"), col("-")
	slots := []SlotContent{{Slot: 0}, {Slot: 1, Filament: &yellow}, {Slot: 2, Filament: &red}, {Slot: 3}}
	if err := f.s.StartLeftovers(f.ctx, "h2", "PLA", fake, "GFL99", slots[:1:1], []Filament{{Type: "PETG", Color: "FF0000"}}); err != ErrFilament {
		t.Fatalf("another material: %v", err)
	}
	if err := f.s.StartLeftovers(f.ctx, "h2", "PLA", "#"+fake, "GFL99", slots, []Filament{col("00FF00"), any, col("0000FF")}); err != nil {
		t.Fatal(err)
	}
	f.settled("h2")
	if len(a.told) != 3 || a.told[0] != fake || a.told[2] != fake {
		t.Fatalf("told %v", a.told)
	}
	// The slot 4 is still free: the first of the plan goes there.
	v := f.view("h2")
	if v.Slots[3].Put == nil || v.Slots[3].Put.Color != "00FF00" || v.Slots[0].Filament.Spool != "A" {
		t.Fatalf("%+v", v.Slots)
	}
	f.see("h2", idle, 0, nil, faked(0), faked(1), faked(2), none(3))
	if v = f.view("h2"); !v.Linked || !v.Slots[0].Ready {
		t.Fatalf("%+v", v)
	}
	st, _ := f.h.Get("h2")
	if sp := st.Trays[1].Spool; sp == nil || !sp.Told || sp.Color != "FFFF00" {
		t.Fatalf("the slot hides what is in it: %+v", sp)
	}

	j := f.begin("h2", 1000, faked(0))
	f.see("h2", pr, 5, nil, on(faked(0)), faked(1), faked(2), none(3))
	f.s.Refresh(f.ctx)
	f.see("h2", pr, 9, nil, none(0), faked(1), faked(2), none(3))
	f.see("h2", pr, 10, nil, none(0), on(faked(1)), faked(2), none(3))
	f.s.Refresh(f.ctx)
	v = f.view("h2")
	if !v.Slots[0].Hold || v.Slots[0].Put != nil || v.Slots[3].Put == nil || v.Slots[1].State != "feeding" {
		t.Fatalf("slot 1 must wait for the last one: %+v", v.Slots)
	}
	f.see("h2", pr, 30, nil, none(0), none(1), on(faked(2)), none(3))
	f.s.Refresh(f.ctx)
	v = f.view("h2") // the last one runs: all may be filled, in order
	if v.Slots[0].Put == nil || v.Slots[0].Put.Color != "00FF00" || v.Slots[1].Put.Color != "-" || v.Slots[3].Put.Color != "0000FF" {
		t.Fatalf("%+v", v.Slots)
	}
	unknown := printer.Tray{Slot: 1, Unidentified: true, RemainPct: -1, RemainG: -1}
	f.see("h2", pr, 40, nil, none(0), unknown, on(faked(2)), none(3)) // in another order than told
	f.see("h2", pr, 41, nil, plain(0), unknown, on(faked(2)), none(3))
	v = f.view("h2")
	if v.Slots[0].Filament.Color != "00FF00" || v.Slots[1].Filament.Color != "-" || len(v.Next) != 1 {
		t.Fatalf("%+v next %+v", v.Slots, v.Next)
	}
	f.see("h2", pr, 60, nil, on(plain(0)), unknown, none(2), none(3))
	f.s.Refresh(f.ctx)
	unknown.Active = true
	f.see("h2", pr, 80, nil, none(0), unknown, none(2), none(3))
	f.s.Refresh(f.ctx)
	f.finish("h2", j, 1000)

	uses, err := f.st.FilamentUses(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, u := range uses {
		c := u.Color
		if u.Leftover {
			c = "-"
		}
		got[c] += u.Grams
	}
	for c, g := range map[string]float64{"000000": 100, "FFFF00": 200, "FF0000": 300, "00FF00": 200, "-": 200} {
		if !near(got[c], g) {
			t.Fatalf("grams by colour %v, want %s %v", got, c, g)
		}
	}
	runouts, _ := f.st.SpoolRunouts(f.ctx)
	if len(runouts) != 4 || runouts[3].Spool != "A" || runouts[2].Color != "FFFF00" || runouts[0].Color != "00FF00" {
		t.Fatalf("runouts %+v", runouts)
	}
	f.wantLeft("A", 0)

	// The end: the printer gets the real colours back.
	if err := f.s.EndLeftovers(f.ctx, "h2"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	f.see("h2", idle, 100, nil, none(0), faked(1), none(2), none(3))
	f.s.Refresh(f.ctx)
	f.settled("h2")
	f.s.Refresh(f.ctx)
	if l := f.s.Leftovers(); len(l) != 0 {
		t.Fatalf("still on: %+v", l)
	}
}

// The mode ends with spools left: each slot is described as it is, a chip is
// read again; the mode survives a restart.
func TestLeftoversEnd(t *testing.T) {
	f := setup(t)
	a := &ams{told: map[int]string{}}
	f.s.UseSlots(a)
	f.see("h2", printer.StateIdle, 0, nil, chip(0, "A", 100), plain(1))
	yellow := col("FFFF00")
	if err := f.s.StartLeftovers(f.ctx, "h2", "PLA", fake, "GFL99", []SlotContent{{Slot: 0}, {Slot: 1, Filament: &yellow}}, nil); err != nil {
		t.Fatal(err)
	}
	f.settled("h2")
	again := New(f.s.log, f.h, f.st)
	again.now = f.s.now
	again.Load(f.ctx)
	again.UseSlots(a)
	f.s = again
	f.see("h2", printer.StateIdle, 0, nil, faked(0), faked(1))
	if v := f.view("h2"); v.Slots[0].Filament.Spool != "A" || v.Slots[1].Filament.Color != "FFFF00" {
		t.Fatalf("%+v", v.Slots)
	}
	f.see("h2", printer.StatePrinting, 10, nil, on(faked(0)), faked(1))
	if err := f.s.EndLeftovers(f.ctx, "h2"); err != nil {
		t.Fatal(err)
	}
	if v := f.view("h2"); !v.Ending || a.told[1] != fake {
		t.Fatal("told during a print")
	}
	f.see("h2", printer.StateFinished, 100, nil, faked(0), faked(1))
	f.s.Refresh(f.ctx)
	f.settled("h2")
	if a.told[0] != "000000" || a.told[1] != "FFFF00" || len(a.read) != 1 || len(f.s.Leftovers()) != 0 {
		t.Fatalf("told %v read %v on %v", a.told, a.read, f.s.Leftovers())
	}
	f.wantLeft("A", 1000)
	if !f.spool("A").Here {
		t.Fatal("the spool is lost")
	}
}
