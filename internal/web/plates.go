package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// UsePlates enables the build plate API.
func (s *Server) UsePlates(m *plates.Manager) { s.plates = m }

func (s *Server) plateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plates", s.handlePlateTypes)
	mux.HandleFunc("PUT /api/printers/{id}/plate", s.handlePlateSet)
	mux.HandleFunc("POST /api/printers/{id}/plate/check", s.handlePlateCheck)
	s.plateUnitRoutes(mux)
}

func (s *Server) handlePlateTypes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, plates.Types)
}

// handlePlateSet records the plate a person says is on a printer: a type
// ({"plate": ""} = unknown), or one of the farm's plates with its side
// ({"unit": 3, "side": 2}; unit -1 = the type stays, which plate is not known).
func (s *Server) handlePlateSet(w http.ResponseWriter, r *http.Request) {
	if s.plates == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	var req struct {
		Plate string `json:"plate"`
		Unit  int64  `json:"unit"`
		Side  int    `json:"side"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {plate} or {unit, side}")
		return
	}
	var p *printer.PlateState
	var err error
	switch {
	case req.Unit > 0:
		p, err = s.plates.SetUnit(r.Context(), r.PathValue("id"), req.Unit, req.Side, "manual")
	case req.Unit < 0: // the type stays, which plate it is is not known
		p, err = s.plates.ForgetUnit(r.Context(), r.PathValue("id"))
	default:
		p, err = s.plates.Set(r.Context(), r.PathValue("id"), req.Plate)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plate": p})
}

// handlePlateCheck asks the printer (or its camera) which plate is on it. The
// printer moves its head; an unhomed printer homes first (about a minute).
func (s *Server) handlePlateCheck(w http.ResponseWriter, r *http.Request) {
	if s.plates == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	p, err := s.plates.Read(r.Context(), r.PathValue("id"))
	if err != nil {
		code := http.StatusBadGateway
		var rej *printer.RejectedError
		switch {
		case errors.Is(err, plates.ErrReading), errors.Is(err, plates.ErrLooking), errors.Is(err, plates.ErrOnBed):
			code = http.StatusConflict
		case errors.Is(err, printer.ErrOffline), errors.As(err, &rej):
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plate": p})
}
