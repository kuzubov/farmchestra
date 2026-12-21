package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/kuzubov/farmchestra/internal/operator"
)

// UseOperator sets the operator task service.
func (s *Server) UseOperator(o *operator.Service) { s.operator = o }

func (s *Server) operatorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/operator", s.handleOperator)
	mux.HandleFunc("POST /api/operator/asks/{id}/answer", s.handleOperatorAnswer)
	mux.HandleFunc("POST /api/operator/errors/hide", s.handleOperatorHideError)
	mux.HandleFunc("POST /api/operator/loads", s.handleOperatorLoad)
	mux.HandleFunc("DELETE /api/operator/loads/{id}", s.handleOperatorLoadDone)
}

// handleOperatorLoad calls the operator to a printer to put spools in
// (operator.LoadCall); a new call for the printer replaces the old one.
func (s *Server) handleOperatorLoad(w http.ResponseWriter, r *http.Request) {
	if s.operator == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	var c operator.LoadCall
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := s.hub.Get(c.PrinterID); !ok {
		writeError(w, http.StatusNotFound, "no such printer")
		return
	}
	c, err := s.operator.AddLoad(r.Context(), c)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// handleOperatorLoadDone closes a load call: the spools are in, or it is cancelled.
func (s *Server) handleOperatorLoadDone(w http.ResponseWriter, r *http.Request) {
	if s.operator == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	if err := s.operator.DropLoad(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleOperatorHideError hides {printer_id, code}: an error the printer keeps
// reporting although nothing is to be done. It shows again when it comes back.
func (s *Server) handleOperatorHideError(w http.ResponseWriter, r *http.Request) {
	if s.operator == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	var req struct {
		PrinterID string `json:"printer_id"`
		Code      string `json:"code"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.PrinterID == "" || req.Code == "" {
		writeError(w, http.StatusBadRequest, "need {printer_id, code}")
		return
	}
	s.operator.Dismiss(req.PrinterID, req.Code)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleOperator lists the operator's tasks and the spool questions closed lately.
func (s *Server) handleOperator(w http.ResponseWriter, r *http.Request) {
	if s.operator == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	o, err := s.operator.Overview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, o)
}

// handleOperatorAnswer records what the operator says a spool is.
func (s *Server) handleOperatorAnswer(w http.ResponseWriter, r *http.Request) {
	if s.operator == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var in operator.Answer
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	a, err := s.operator.Answer(r.Context(), id, in)
	switch {
	case errors.Is(err, operator.ErrNoQuestion):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, operator.ErrBadAnswer):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, a)
	}
}
