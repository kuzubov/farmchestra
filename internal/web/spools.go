package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/spools"
)

// UseSpools serves the filament counted by spool.
func (s *Server) UseSpools(x *spools.Service) { s.spools = x }

func (s *Server) spoolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spools", s.handleSpools)
	mux.HandleFunc("GET /api/spools/{uuid}/uses", s.handleSpoolUses)
	mux.HandleFunc("PATCH /api/spools/{uuid}", s.handleSpoolEdit)
	mux.HandleFunc("PUT /api/printers/{id}/slots/spool", s.handleSpoolPick)
}

func spoolError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, spools.ErrNoSpool):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, spools.ErrNoSlot), errors.Is(err, spools.ErrBad):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, spools.ErrEmpty), errors.Is(err, spools.ErrChip), errors.Is(err, spools.ErrInUse):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) spoolsReady(w http.ResponseWriter) bool {
	if s.spools == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return false
	}
	return true
}

// handleSpools lists the spools with a chip and what is left on each.
func (s *Server) handleSpools(w http.ResponseWriter, r *http.Request) {
	if !s.spoolsReady(w) {
		return
	}
	l, err := s.spools.List(r.Context())
	if err != nil {
		spoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// handleSpoolUses lists the prints made from a spool.
func (s *Server) handleSpoolUses(w http.ResponseWriter, r *http.Request) {
	if !s.spoolsReady(w) {
		return
	}
	l, err := s.spools.Uses(r.Context(), r.PathValue("uuid"))
	if err != nil {
		spoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// handleSpoolEdit corrects a spool ({left_g, note, empty}, each optional).
func (s *Server) handleSpoolEdit(w http.ResponseWriter, r *http.Request) {
	if !s.spoolsReady(w) {
		return
	}
	var c spools.Change
	if json.NewDecoder(r.Body).Decode(&c) != nil {
		writeError(w, http.StatusBadRequest, "need {left_g, note, empty}")
		return
	}
	if err := s.spools.Edit(r.Context(), r.PathValue("uuid"), c); err != nil {
		spoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSpoolPick says which known spool is in a slot whose printer does not
// read its chip ({unit, slot, ext_id, spool}; spool "" takes it back).
func (s *Server) handleSpoolPick(w http.ResponseWriter, r *http.Request) {
	if !s.spoolsReady(w) {
		return
	}
	var b struct {
		Unit  int     `json:"unit"`
		Slot  int     `json:"slot"`
		ExtID int     `json:"ext_id"`
		Spool *string `json:"spool"`
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Spool == nil {
		writeError(w, http.StatusBadRequest, "need {unit, slot, spool}")
		return
	}
	if err := s.spools.Pick(r.Context(), r.PathValue("id"), b.Unit, b.Slot, b.ExtID, *b.Spool); err != nil {
		spoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
