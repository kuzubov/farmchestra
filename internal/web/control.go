package web

import (
	"net"
	"net/http"
)

// UseStop enables POST /api/server/stop: stop is called to shut the server
// down cleanly (used by the tray program on this computer).
func (s *Server) UseStop(stop func(), version string) {
	s.stop = stop
	s.version = version
}

func (s *Server) controlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/server/health", s.handleHealth)
	mux.HandleFunc("POST /api/server/stop", s.handleStop)
}

// handleHealth is a cheap "the server is up" answer.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.version})
}

// handleStop shuts the server down. Only a request from this computer is
// accepted: nobody on the network can stop the farm.
func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if !fromLoopback(r) {
		writeError(w, http.StatusForbidden, "the server can be stopped only from the computer it runs on")
		return
	}
	if s.stop == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	s.log.Info("stop asked", "from", r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	go s.stop()
}

func fromLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
