package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/fleet"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/printer/bambu"
	"github.com/kuzubov/farmchestra/internal/printer/mock"
	"github.com/kuzubov/farmchestra/internal/recording"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

func setup(t *testing.T) (*httptest.Server, *hub.Hub) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := hub.New(log, st)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	registry := bambu.NewRegistry(log)
	sm := storage.New(log, h)
	rec := recording.New(log, h, st)
	fl := fleet.New(ctx, log, h, st, sm, rec, registry, func(pc printer.Config) (printer.Driver, error) { return mock.New(pc), nil })
	for _, label := range []string{"1", "2"} {
		pc := printer.Config{Host: "mock-" + label, Brand: "mock", Label: label}
		if err := st.ResolvePrinter(ctx, &pc); err != nil {
			t.Fatal(err)
		}
		if err := fl.Start(pc); err != nil {
			t.Fatal(err)
		}
	}
	// wait until the simulators published their first status
	deadline := time.Now().Add(3 * time.Second)
	for {
		ok := true
		for _, s := range h.Snapshot() {
			ok = ok && s.Online
		}
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	srv := httptest.NewServer(New(log, h, st, func() any { return nil }, fl, sm, t.TempDir(), rec, nil).Handler())
	t.Cleanup(srv.Close)
	return srv, h
}

func do(t *testing.T, method, url, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestCommands(t *testing.T) {
	srv, h := setup(t)
	id := h.Snapshot()[0].ID
	url := srv.URL + "/api/printers/" + id + "/command"

	if code, m := do(t, "POST", url, `{"action":"light_on"}`); code != 200 || m["confirmed"] != true {
		t.Errorf("light_on: %d %v", code, m)
	}
	if s, _ := h.Get(id); s.Light != "on" {
		t.Errorf("light state = %q", s.Light)
	}
	// The simulator is idle at start: pausing must be rejected by the printer.
	if code, m := do(t, "POST", url, `{"action":"pause"}`); code != http.StatusConflict {
		t.Errorf("pause while idle: %d %v", code, m)
	}
	if code, _ := do(t, "POST", url, `{"action":"explode"}`); code != http.StatusBadRequest {
		t.Errorf("unknown action: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/api/printers/nope/command", `{"action":"pause"}`); code != http.StatusNotFound {
		t.Errorf("unknown printer: %d", code)
	}
}

func TestRelabel(t *testing.T) {
	srv, h := setup(t)
	ps := h.Snapshot()
	url := srv.URL + "/api/printers/" + ps[0].ID

	code, m := do(t, "PATCH", url, `{"label":"R2-3-04","name":"Shelf printer"}`)
	if code != 200 || m["label"] != "R2-3-04" || m["name"] != "Shelf printer" {
		t.Errorf("relabel: %d %v", code, m)
	}
	// The next status from the driver must not overwrite the new label.
	time.Sleep(1200 * time.Millisecond)
	if s, _ := h.Get(ps[0].ID); s.Label != "R2-3-04" {
		t.Errorf("label overwritten by driver: %q", s.Label)
	}
	if code, _ := do(t, "PATCH", url, `{"label":"2"}`); code != http.StatusConflict {
		t.Errorf("duplicate label: %d", code)
	}
	if code, _ := do(t, "PATCH", url, `{"label":"  "}`); code != http.StatusBadRequest {
		t.Errorf("empty label: %d", code)
	}
}

func TestAppFallbackAndMonitor(t *testing.T) {
	srv, _ := setup(t)
	resp, err := http.Get(srv.URL + "/monitor/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "Farmchestra Monitor") {
		t.Errorf("monitor: %d", resp.StatusCode)
	}
	resp, err = http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("app root: %d", resp.StatusCode)
	}
}

func TestAddRemovePrinter(t *testing.T) {
	srv, h := setup(t)
	code, m := do(t, "POST", srv.URL+"/api/printers", `{"brand":"mock","name":"Added"}`)
	if code != http.StatusCreated || m["label"] != "3" || m["name"] != "Added" {
		t.Fatalf("add: %d %v", code, m)
	}
	id, _ := m["id"].(string)
	if len(h.Snapshot()) != 3 {
		t.Fatalf("printers after add: %d", len(h.Snapshot()))
	}
	if code, _ := do(t, "POST", srv.URL+"/api/printers", `{"brand":"mock","host":"mock-1"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("duplicate host: %d", code)
	}
	if code, _ := do(t, "POST", srv.URL+"/api/printers", `{"brand":"bambu","host":"10.0.0.1"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("bambu without code: %d", code)
	}
	if code, m := do(t, "DELETE", srv.URL+"/api/printers/"+id, ""); code != 200 {
		t.Fatalf("remove: %d %v", code, m)
	}
	time.Sleep(1200 * time.Millisecond) // a late status of the stopped driver must not bring it back
	if _, ok := h.Get(id); ok || len(h.Snapshot()) != 2 {
		t.Errorf("printer still present after remove")
	}
	if code, _ := do(t, "DELETE", srv.URL+"/api/printers/"+id, ""); code != http.StatusNotFound {
		t.Errorf("remove twice: %d", code)
	}
}
