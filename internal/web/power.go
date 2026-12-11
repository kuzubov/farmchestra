package web

import (
	"encoding/json"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/power"
)

// UsePower enables the soft stop endpoints (Settings > Farm power).
func (s *Server) UsePower(m *power.Manager) { s.power = m }

func (s *Server) powerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/server/power", s.handlePowerStatus)
	mux.HandleFunc("POST /api/server/power", s.handlePower)
	mux.HandleFunc("POST /api/server/power/cancel", s.handlePowerCancel)
}

func (s *Server) handlePowerStatus(w http.ResponseWriter, r *http.Request) {
	if s.power == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	writeJSON(w, http.StatusOK, s.power.Status())
}

// handlePower starts a soft stop: {"action": "restart_server" | "restart_pc" |
// "shutdown_pc", "force": false}. force = do not wait for the work under way.
func (s *Server) handlePower(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action power.Action `json:"action"`
		Force  bool         `json:"force"`
	}
	if s.power == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return
	}
	if req.Action == power.StopServer {
		writeError(w, http.StatusBadRequest, "the server alone is stopped from the tray")
		return
	}
	s.log.Info("farm power asked", "action", req.Action, "force", req.Force, "from", r.RemoteAddr)
	if err := s.power.Request(req.Action, req.Force); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.power.Status())
}

func (s *Server) handlePowerCancel(w http.ResponseWriter, r *http.Request) {
	if s.power == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := s.power.Cancel(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.power.Status())
}
