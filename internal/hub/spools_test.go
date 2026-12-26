package hub

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func trays(ts ...printer.Tray) printer.Status {
	return printer.Status{ID: "p", Online: true, State: printer.StateIdle,
		AMS: []printer.AMSUnit{{ID: 16}}, Trays: ts}
}

func emptySlot(slot int) printer.Tray {
	return printer.Tray{Unit: 16, Slot: slot, Empty: true}
}

func TestSpoolEvents(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	prev := trays(emptySlot(0), emptySlot(2))

	// A spool without a tag: first sensed without a description, then the AMS
	// gives back the slot's old one (white). Not named yet.
	cur := trays(emptySlot(0), printer.Tray{Unit: 16, Slot: 2, Unidentified: true})
	if ev := h.spoolEvents(prev, &cur, true); len(ev) != 0 {
		t.Fatalf("insert must wait for the tag read: %v", kinds(ev))
	}
	if !cur.Trays[1].Unverified {
		t.Errorf("new spool must be unverified")
	}
	prev = cur
	white := printer.Tray{Unit: 16, Slot: 2, Type: "PLA", Color: "FFFFFF", ProfileID: "GFA01"}
	cur = trays(emptySlot(0), white)
	h.spoolEvents(prev, &cur, true)
	if !cur.Trays[1].Unverified {
		t.Errorf("the old description given back is not a name")
	}
	// After the settle time the insert is announced as unknown.
	h.unverified["p"][slotKey{16, 2, 0}].since = time.Now().Add(-settleTime)
	prev = cur
	cur = trays(emptySlot(0), white)
	if ev := h.spoolEvents(prev, &cur, true); len(ev) != 1 || ev[0].Kind != "spool_inserted" || ev[0].Data["slot_name"] != "A3" {
		t.Fatalf("insert event: %+v", ev)
	}
	// Named on the screen: description changes -> verified.
	prev = cur
	blue := white
	blue.Color = "56B7E6"
	cur = trays(emptySlot(0), blue)
	h.spoolEvents(prev, &cur, true)
	if cur.Trays[1].Unverified {
		t.Errorf("a new description is a name")
	}

	// A spool with a tag: announced as soon as the tag is read, never unverified.
	prev = cur
	cur = trays(printer.Tray{Unit: 16, Slot: 0, Unidentified: true, Reading: true}, blue)
	h.spoolEvents(prev, &cur, true)
	h.unverified["p"][slotKey{16, 0, 0}].since = time.Now().Add(-20 * time.Second)
	prev = cur
	cur = trays(printer.Tray{Unit: 16, Slot: 0, Unidentified: true, Reading: true}, blue)
	if ev := h.spoolEvents(prev, &cur, true); len(ev) != 0 {
		t.Fatalf("no announcement while the AMS is reading: %v", kinds(ev))
	}
	prev = cur
	cur = trays(printer.Tray{Unit: 16, Slot: 0, Type: "PLA", Color: "C2E189", RFID: true, Brand: "PLA Matte"}, blue)
	if ev := h.spoolEvents(prev, &cur, true); len(ev) != 1 || ev[0].Kind != "spool_inserted" {
		t.Fatalf("tag insert event: %+v", ev)
	}
	if cur.Trays[0].Unverified {
		t.Errorf("a tag names the spool")
	}

	// Taken out.
	prev = cur
	cur = trays(emptySlot(0), blue)
	if ev := h.spoolEvents(prev, &cur, true); len(ev) != 1 || ev[0].Kind != "spool_removed" {
		t.Fatalf("remove event: %+v", ev)
	}

	// The farm names a slot itself.
	prev = cur
	cur = trays(emptySlot(0), printer.Tray{Unit: 16, Slot: 2, Unidentified: true})
	h.spoolEvents(trays(emptySlot(0), emptySlot(2)), &cur, true)
	h.MarkSlotNamed("p", 16, 2, 0)
	prev = cur
	cur = trays(emptySlot(0), blue)
	h.spoolEvents(prev, &cur, true)
	if cur.Trays[1].Unverified {
		t.Errorf("named by the farm")
	}
}

// A spool announced as unknown and then named on the printer's screen is named.
func TestSpoolNamedAfterUnknown(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	prev := trays(emptySlot(0))
	cur := trays(printer.Tray{Unit: 16, Slot: 0, Unidentified: true})
	h.spoolEvents(prev, &cur, true)
	h.unverified["p"][slotKey{16, 0, 0}].since = time.Now().Add(-settleTime)
	prev = cur
	cur = trays(printer.Tray{Unit: 16, Slot: 0, Unidentified: true})
	if ev := h.spoolEvents(prev, &cur, true); len(ev) != 1 || !cur.Trays[0].Unverified {
		t.Fatalf("unknown insert: %+v %+v", ev, cur.Trays[0])
	}
	prev = cur
	cur = trays(printer.Tray{Unit: 16, Slot: 0, Type: "PLA", Color: "000000", ProfileID: "GFA01"})
	h.spoolEvents(prev, &cur, true)
	if cur.Trays[0].Unverified {
		t.Errorf("set on the screen after an unknown insert must count as named")
	}
}

// An H2D gives the slot's old description back a second after it is done
// reading the chip: that is not a name (seen live 2026-12-26).
func TestOldDescriptionAfterReading(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	blank := printer.Tray{Unit: 16, Slot: 0, Unidentified: true}
	reading := blank
	reading.Reading = true
	red := printer.Tray{Unit: 16, Slot: 0, Type: "PLA", Color: "FF0000", ProfileID: "GFL99"}
	prev := trays(emptySlot(0))
	see := func(x printer.Tray) (printer.Tray, []printer.Event) {
		cur := trays(x)
		ev := h.spoolEvents(prev, &cur, true)
		prev = cur
		return cur.Trays[0], ev
	}
	see(blank)
	h.unverified["p"][slotKey{16, 0, 0}].since = time.Now().Add(-22 * time.Second)
	see(reading)
	if _, ev := see(blank); len(ev) != 0 {
		t.Fatalf("announced as unknown at once: %v", kinds(ev))
	}
	if x, ev := see(red); !x.Unverified || len(ev) != 1 {
		t.Fatalf("the old description counts as a name: %+v %v", x, kinds(ev))
	}
}

// A Creality CFS gives the old description back half a minute after the slot
// was announced as unknown (seen live on a K2 Plus 2026-12-26).
func TestOldDescriptionComesLate(t *testing.T) {
	for _, c := range []struct {
		color string
		after time.Duration
		sure  bool
	}{{"000000", 35 * time.Second, false}, {"FF0000", 35 * time.Second, true}, {"000000", 3 * time.Minute, true}} {
		h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
		blank := printer.Tray{Unit: 16, Slot: 0, Unidentified: true}
		prev := trays(emptySlot(0))
		see := func(x printer.Tray) printer.Tray {
			cur := trays(x)
			h.spoolEvents(prev, &cur, true)
			prev = cur
			return cur.Trays[0]
		}
		see(blank)
		h.MarkSlotUnsure("p", 16, 0, 0, "PLA", "000000")
		m := h.unverified["p"][slotKey{16, 0, 0}]
		m.since = time.Now().Add(-c.after)
		see(blank)
		if !m.unknown {
			t.Fatal("not announced as unknown")
		}
		if x := see(printer.Tray{Unit: 16, Slot: 0, Type: "PLA", Color: c.color}); x.Unverified == c.sure {
			t.Fatalf("%+v: %+v", c, x)
		}
	}
}
