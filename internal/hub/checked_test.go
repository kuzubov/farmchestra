package hub

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/kuzubov/farmchestra/internal/hms"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// An H2S keeps "homing failed" in its list while it is idle: a person checks
// the printer, the error stops nothing any more until it comes anew.
func TestCheckError(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const homing = "0300_1800_0001_0005"
	idle := printer.Status{ID: "p1", Online: true, State: printer.StateIdle, ErrorsKnown: true, Errors: []printer.HMSError{{Code: homing}}}
	start := func() *Hub {
		h := New(log, st)
		h.UseHMS(nil, nil, nil)
		h.LoadChecked(context.Background())
		h.Register(printer.Config{ID: "p1"})
		return h
	}
	level := func(h *Hub) string {
		s, _ := h.Get("p1")
		if len(s.Errors) == 0 {
			return "none"
		}
		return s.Errors[0].Level
	}
	h := start()
	h.UpdateStatus(idle)
	if level(h) != "critical" {
		t.Fatalf("level %s", level(h))
	}
	if err := h.CheckError("p1", "0300_0000_0001_0001"); !errors.Is(err, ErrNoSuchError) {
		t.Errorf("an error it does not report: %v", err)
	}
	busy := idle
	busy.State = printer.StatePaused
	h.UpdateStatus(busy)
	if err := h.CheckError("p1", homing); !errors.Is(err, ErrPrinterBusy) {
		t.Errorf("paused print: %v", err)
	}
	h.UpdateStatus(idle)
	if err := h.CheckError("p1", homing); err != nil || level(h) != "info" {
		t.Fatalf("checked: %v, level %s", err, level(h))
	}
	h.UpdateStatus(idle) // the printer goes on reporting it
	if s, _ := h.Get("p1"); level(h) != "info" || !s.Errors[0].Checked {
		t.Errorf("next report: %+v", s.Errors)
	}

	h = start() // the farm was restarted
	h.UpdateStatus(printer.Status{ID: "p1"})
	h.UpdateStatus(idle)
	if level(h) != "info" {
		t.Errorf("after a restart: level %s", level(h))
	}

	// It fails again while the old error still stands: somebody has to look again.
	again := idle
	again.PrintError = "0300_4000"
	h.UpdateStatus(again)
	if level(h) != "critical" {
		t.Errorf("failed again: level %s", level(h))
	}
	h.UpdateStatus(idle)
	if err := h.CheckError("p1", homing); err != nil {
		t.Fatal(err)
	}
	// Gone and back: a new error.
	gone := idle
	gone.Errors = nil
	h.UpdateStatus(gone)
	h.UpdateStatus(idle)
	if level(h) != "critical" {
		t.Errorf("gone and back: level %s", level(h))
	}
}

// A Creality printer sends a key: Creality's text for it is shown, with the
// slot the driver named; without the texts the printer's own words stay.
func TestCrealityErrorText(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dir := t.TempDir()
	texts := `{"date":"2026-12-31","errors":{"2836":{"code":"FR2836","text":"Feed issue."}}}`
	for _, want := range []string{"extrude error (slot 1B)", "FR2836: Feed issue. (slot 1B)"} {
		h := New(log, st)
		h.UseHMS(hms.Load(log, dir), nil, nil)
		h.Register(printer.Config{ID: "p1"})
		s := printer.Status{ID: "p1", Online: true, State: printer.StateFailed, ErrorsKnown: true, PrintError: `{"code":"key836","msg":"extrude error"}`,
			Errors: []printer.HMSError{{Code: "key836", Own: "critical", Text: "extrude error (slot 1B)"}}}
		h.UpdateStatus(s)
		got, _ := h.Get("p1")
		if e := got.Errors[0]; e.Text != want || e.Level != "critical" || (e.URL != "") != (got.PrintErrorText == "FR2836: Feed issue.") {
			t.Errorf("%+v, print error %q, want %q", e, got.PrintErrorText, want)
		}
		if err := os.WriteFile(filepath.Join(dir, "creality_en.json"), []byte(texts), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
