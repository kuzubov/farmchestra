package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStopOnlyFromThisComputer(t *testing.T) {
	stopped := make(chan struct{}, 1)
	s := &Server{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.UseStop(func() { stopped <- struct{}{} }, "test")
	mux := http.NewServeMux()
	s.controlRoutes(mux)

	r := httptest.NewRequest("POST", "/api/server/stop", nil)
	r.RemoteAddr = "192.168.1.20:50000"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("stop from the network: got %d, want 403", w.Code)
	}

	r = httptest.NewRequest("GET", "/api/server/health", nil)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("health: got %d", w.Code)
	}

	r = httptest.NewRequest("POST", "/api/server/stop", nil)
	r.RemoteAddr = "127.0.0.1:50000"
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("stop from this computer: got %d", w.Code)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop was not called")
	}
}
