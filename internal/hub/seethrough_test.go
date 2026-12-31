package hub

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

type slotWriter struct{ err error }

func (w slotWriter) SetSlot(context.Context, printer.SlotSetting) error { return w.err }

// A CFS forgets that a filament is see-through; the farm keeps it for the slot
// until the spool leaves, also over a restart.
func TestSeeThroughSlot(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := New(log, st)
	h.Register(printer.Config{ID: "p"})
	slot := func(color string) printer.Tray { return printer.Tray{Unit: 0, Slot: 1, Type: "PLA", Color: color} }
	show := func(h *Hub, tr printer.Tray) string {
		h.UpdateStatus(trays(tr))
		s, _ := h.Get("p")
		return s.Trays[0].Color
	}
	write := func(color string, err error) {
		_ = h.WriteSlot(context.Background(), "p", slotWriter{err}, printer.SlotSetting{Unit: 0, Slot: 1, Type: "PLA", Color: color})
	}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	check("plain", show(h, slot("8E8E8E")), "8E8E8E")
	write("8E8E8E80", errors.New("refused"))
	check("refused by the printer", show(h, slot("8E8E8E")), "8E8E8E")
	write("8E8E8E80", nil)
	check("old description for a moment", show(h, slot("FF0000")), "FF0000")
	check("marked", show(h, slot("8E8E8E")), "8E8E8E80")
	h = New(log, st)
	h.Register(printer.Config{ID: "p"})
	check("after a restart", show(h, slot("8E8E8E")), "8E8E8E80")
	h.UpdateStatus(printer.Status{ID: "p"})
	check("after being off", show(h, slot("8E8E8E")), "8E8E8E80")
	show(h, printer.Tray{Unit: 0, Slot: 1, Empty: true})
	check("another spool", show(h, slot("8E8E8E")), "8E8E8E")
	write("8E8E8E80", nil)
	write("8E8E8E", nil)
	check("told to be solid", show(h, slot("8E8E8E")), "8E8E8E")
	write("8E8E8E80", nil)
	h.clear["p"]["0:1"].At = time.Now().Add(-time.Hour)
	show(h, slot("FF0000"))
	check("renamed at the printer and back", show(h, slot("8E8E8E")), "8E8E8E")
	check("a printer that keeps it", show(h, slot("8E8E8E80")), "8E8E8E80")
}
