package operator

import (
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// A call to load spools shows on the operator page, survives a restart and
// closes when done or when the printer starts printing.
func TestLoadCall(t *testing.T) {
	s, h, ctx := setup(t)
	h.UpdateStatus(h2d(printer.StateIdle, empty))
	if _, err := s.AddLoad(ctx, LoadCall{PrinterID: "h2d"}); err == nil {
		t.Fatal("a call without spools was taken")
	}
	c, err := s.AddLoad(ctx, LoadCall{PrinterID: "h2d", TaskID: 4, Plate: 2, Items: []LoadItem{
		{Unit: 0, Slot: 1, SlotName: "A2", Material: "pla", Color: "#ffffffff", ColorName: "white"}}})
	if err != nil || c.Items[0].Material != "PLA" || c.Items[0].Color != "FFFFFF" {
		t.Fatalf("add %+v %v", c, err)
	}
	o, _ := s.Overview(ctx)
	if len(o.Tasks) != 1 || o.Tasks[0].Kind != KindLoad || o.Tasks[0].Load.Plate != 2 {
		t.Fatalf("overview %+v", o.Tasks)
	}

	again := New(s.log, s.hub, s.store, noDrivers{}, s.filaments)
	again.loadLoads(ctx)
	if l := again.Loads(); len(l) != 1 || l[0].ID != c.ID {
		t.Fatalf("after restart %+v", l)
	}

	// Printing right after the call: the old report, kept; later: closed.
	s.onStatus(ctx, h2d(printer.StatePrinting, pure))
	if len(s.Loads()) != 1 {
		t.Fatal("closed at once")
	}
	s.loads["h2d"].At = time.Now().Add(-time.Minute)
	s.onStatus(ctx, h2d(printer.StatePrinting, pure))
	if len(s.Loads()) != 0 {
		t.Fatal("kept while the printer prints")
	}

	c, _ = again.AddLoad(ctx, LoadCall{PrinterID: "h2d", Items: []LoadItem{{Material: "PETG", Color: "000000"}}})
	if err := again.DropLoad(ctx, c.ID); err != nil || len(again.Loads()) != 0 {
		t.Fatalf("drop %v", err)
	}
	if err := again.DropLoad(ctx, c.ID); err != ErrNoLoad {
		t.Fatalf("second drop %v", err)
	}
}
