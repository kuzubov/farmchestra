package hub

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hms"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func kinds(evs []printer.Event) []string {
	out := []string{}
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return out
}

func TestDiff(t *testing.T) {
	base := printer.Status{ID: "p", Online: true, State: printer.StateIdle}

	printing := base
	printing.State = printer.StatePrinting
	if k := kinds(diff(base, printing, true)); len(k) != 1 || k[0] != "print_started" {
		t.Errorf("idle->printing: %v", k)
	}

	finished := printing
	finished.State = printer.StateFinished
	if k := kinds(diff(printing, finished, true)); len(k) != 1 || k[0] != "print_finished" {
		t.Errorf("printing->finished: %v", k)
	}

	off := printing
	off.Online, off.State = false, printer.StateOffline
	if k := kinds(diff(printing, off, true)); len(k) != 1 || k[0] != "offline" {
		t.Errorf("offline: %v", k)
	}
	// Coming back online in a different state must not produce a fake state event.
	if k := kinds(diff(off, finished, true)); len(k) != 1 || k[0] != "online" {
		t.Errorf("online: %v", k)
	}

	if k := diff(printer.Status{}, printing, false); len(k) != 0 {
		t.Errorf("first status must not emit events: %v", kinds(k))
	}
}

func TestHMSEvents(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	// Code A was active before the restart; B is ignored by a farm rule.
	h.UseHMS(nil, map[string]Rule{"0500_0300_0002_000E": {Level: hms.Ignore}},
		map[string]map[string]bool{"p1": {"0300_9600_0001_0002": true}})
	h.Register(printer.Config{ID: "p1"})
	sub, cancel := h.Subscribe()
	defer cancel()

	// A partial report right after connecting has no error list: no events.
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StateIdle})
	st := printer.Status{ID: "p1", Online: true, State: printer.StateIdle, ErrorsKnown: true,
		Errors: []printer.HMSError{{Code: "0300_9600_0001_0002"}, {Code: "0500_0300_0002_000E"}, {Code: "0500_0100_0003_0004"}}}
	h.UpdateStatus(st)
	st.Errors = st.Errors[:2] // SD card warning cleared
	h.UpdateStatus(st)

	var got []string
	for len(sub) > 0 {
		m := <-sub
		if m.Type == "event" && m.Event.Data["code"] != nil {
			got = append(got, m.Event.Kind+" "+m.Event.Data["code"].(string))
		}
	}
	want := []string{"hms_error 0500_0100_0003_0004", "hms_cleared 0500_0100_0003_0004"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	s, _ := h.Get("p1")
	if s.Errors[0].Level != "critical" || s.Errors[1].Level != "ignore" {
		t.Errorf("levels: %+v", s.Errors)
	}
	h.SetRule("0300_9600_0001_0002", Rule{Level: hms.Info, Note: "door sensor"})
	if s, _ := h.Get("p1"); s.Errors[0].Level != "info" || s.Errors[0].Note != "door sensor" {
		t.Errorf("rule not applied: %+v", s.Errors[0])
	}
}

func TestNoRepeatedConnected(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	h.UseConnectivity(map[string]store.Connectivity{"p1": {Online: true}}) // was online when the server stopped
	h.Register(printer.Config{ID: "p1"})
	sub, cancel := h.Subscribe()
	defer cancel()
	h.UpdateStatus(printer.Status{ID: "p1", Online: true})  // reconnect after restart: no event
	h.UpdateStatus(printer.Status{ID: "p1", Online: false}) // real disconnect
	h.UpdateStatus(printer.Status{ID: "p1", Online: true})  // real reconnect
	var got []string
	for len(sub) > 0 {
		if m := <-sub; m.Type == "event" {
			got = append(got, m.Event.Kind)
		}
	}
	if fmt.Sprint(got) != "[offline online]" {
		t.Errorf("events = %v", got)
	}
}

func TestHostTaken(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	h.Register(printer.Config{ID: "k2"})
	h.Register(printer.Config{ID: "a2l"})
	h.UpdateStatus(printer.Status{ID: "k2", Host: "192.168.1.9", Online: false})
	h.UpdateStatus(printer.Status{ID: "a2l", Host: "192.168.1.9", Online: true})
	if !h.HostTaken("192.168.1.9", "k2") {
		t.Error("old K2 address used by the online A2L: want taken")
	}
	if h.HostTaken("192.168.1.9", "a2l") {
		t.Error("a printer does not take its own address")
	}
	h.UpdateStatus(printer.Status{ID: "a2l", Host: "192.168.1.9", Online: false})
	if h.HostTaken("192.168.1.9", "k2") {
		t.Error("an offline printer does not take an address")
	}
}

func TestOfflineSince(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	at := time.Date(2026, 12, 6, 13, 4, 0, 0, time.UTC)
	h.UseConnectivity(map[string]store.Connectivity{"p1": {Online: false, At: at}}) // off when the server stopped
	h.Register(printer.Config{ID: "p1"})
	h.UpdateStatus(printer.Status{ID: "p1"})
	if s, _ := h.Get("p1"); !s.OfflineSince.Equal(at) {
		t.Fatalf("offline since %v, want %v", s.OfflineSince, at)
	}
	h.UpdateStatus(printer.Status{ID: "p1", Online: true})
	if s, _ := h.Get("p1"); !s.OfflineSince.IsZero() {
		t.Fatalf("online printer has offline since %v", s.OfflineSince)
	}
	h.UpdateStatus(printer.Status{ID: "p1", Online: false})
	if s, _ := h.Get("p1"); s.OfflineSince.IsZero() || s.OfflineSince.Equal(at) {
		t.Fatalf("disconnect not stamped: %v", s.OfflineSince)
	}
}

// A printer recorded online when the server stopped without recording it
// going off, and off since the start, is marked off from the start; one that
// came back is left alone.
func TestMarkUnseen(t *testing.T) {
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	h.UseConnectivity(map[string]store.Connectivity{"off": {Online: true}, "back": {Online: true}, "was_off": {Online: false}})
	for _, id := range []string{"off", "back", "was_off"} {
		h.Register(printer.Config{ID: id})
		h.UpdateStatus(printer.Status{ID: id})
	}
	h.UpdateStatus(printer.Status{ID: "back", Online: true})
	sub, cancel := h.Subscribe()
	defer cancel()
	started := time.Date(2026, 12, 20, 7, 0, 0, 0, time.UTC)
	h.MarkUnseen(started)
	var got []printer.Event
	for len(sub) > 0 {
		if m := <-sub; m.Type == "event" {
			got = append(got, *m.Event)
		}
	}
	if len(got) != 1 || got[0].PrinterID != "off" || got[0].Kind != "offline" || !got[0].Time.Equal(started) {
		t.Fatalf("events %+v", got)
	}
	if s, _ := h.Get("off"); !s.OfflineSince.IsZero() && !s.OfflineSince.Equal(started) {
		t.Errorf("offline since %v", s.OfflineSince)
	}
	// Coming online later records it again.
	h.UpdateStatus(printer.Status{ID: "off", Online: true})
	if m := <-sub; m.Type != "event" || m.Event.Kind != "online" {
		t.Errorf("after coming back: %+v", m)
	}
	h.MarkUnseen(started) // nothing more
	for len(sub) > 0 {
		if m := <-sub; m.Type == "event" {
			t.Errorf("repeated: %+v", m.Event)
		}
	}
}
