package recording

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/printer/mock"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestPolicy(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pc := printer.Config{Host: "mock-1", Brand: "mock"}
	if err := st.ResolvePrinter(ctx, &pc); err != nil {
		t.Fatal(err)
	}
	h := hub.New(log, st)
	h.Register(pc)
	d := mock.New(pc)
	m := New(log, h, st)
	m.Add(ctx, d)
	go m.Run(ctx)
	time.Sleep(20 * time.Millisecond)
	go d.Run(ctx, h)

	recording := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			s, _ := h.Get(pc.ID)
			if s.Recording == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("recording = %q, want %q", s.Recording, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	recording("off") // the farm default turns it off
	if err := m.SetMode(ctx, pc.ID, Once); err != nil {
		t.Fatal(err)
	}
	recording("on")
	h.Emit(printer.Event{PrinterID: pc.ID, Kind: "print_finished"})
	recording("off") // "once" ends with the print
	if s, _ := h.Get(pc.ID); s.RecordingMode != Off {
		t.Errorf("mode after print = %q", s.RecordingMode)
	}

	if err := m.SetMode(ctx, pc.ID, Always); err != nil {
		t.Fatal(err)
	}
	recording("on")
	settings, _ := st.AllPrinterSettings(ctx)
	if settings[pc.ID].Recording != Always {
		t.Errorf("always not stored: %+v", settings[pc.ID])
	}
	// "once" is never stored
	_ = m.SetMode(ctx, pc.ID, Once)
	settings, _ = st.AllPrinterSettings(ctx)
	if settings[pc.ID].Recording != Off {
		t.Errorf("once must not be stored: %+v", settings[pc.ID])
	}
}
