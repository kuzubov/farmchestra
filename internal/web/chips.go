package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/kuzubov/farmchestra/internal/chips"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// UseChips enables reading the chips of spools.
func (s *Server) UseChips(m *chips.Manager) { s.chips = m }

func (s *Server) chipRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/printers/{id}/slots/read", s.handleReadChip)
	mux.HandleFunc("GET /api/chips/auto", s.handleChipAuto)
	mux.HandleFunc("PUT /api/chips/auto", s.handleChipAutoSave)
}

// handleReadChip has the AMS read the chip of the spool in a slot
// ({unit, slot}) and answers what the slot holds ({tray}). The AMS turns the
// spool for up to half a minute; the request waits for it.
func (s *Server) handleReadChip(w http.ResponseWriter, r *http.Request) {
	if s.chips == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	var req chips.Slot
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {unit, slot}")
		return
	}
	// A page closed meanwhile does not end the reading.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	t, err := s.chips.Read(ctx, r.PathValue("id"), req)
	var rej *printer.RejectedError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"tray": t})
	case errors.Is(err, printer.ErrUnsupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	case errors.Is(err, chips.ErrNoSlot):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, printer.ErrOffline):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, chips.ErrBusy), errors.Is(err, chips.ErrLoaded), errors.Is(err, chips.ErrReading),
		errors.Is(err, chips.ErrEmpty), errors.As(err, &rej):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

// handleChipAuto answers {on}: whether the farm asks for the chips by itself.
func (s *Server) handleChipAuto(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.Setting(r.Context(), chips.AutoKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"on": v != "off"})
}

// handleChipAutoSave sets {on}.
func (s *Server) handleChipAutoSave(w http.ResponseWriter, r *http.Request) {
	var b struct {
		On *bool `json:"on"`
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.On == nil {
		writeError(w, http.StatusBadRequest, "need {on}")
		return
	}
	v := "off"
	if *b.On {
		v = "on"
	}
	if err := s.store.SetSetting(r.Context(), chips.AutoKey, v); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
