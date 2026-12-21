package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

func (s *Server) nozzleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/printers/{id}/nozzles", s.handleNozzles)
	mux.HandleFunc("GET /api/nozzles", s.handleAllNozzles)
	mux.HandleFunc("POST /api/printers/{id}/nozzles", s.handleNozzleInstall)
	mux.HandleFunc("PUT /api/nozzles/{nid}", s.handleNozzleUpdate)
	mux.HandleFunc("POST /api/nozzles/{nid}/remove", s.handleNozzleRemove)
	mux.HandleFunc("GET /api/nozzles/wear-rules", s.handleWearRules)
	mux.HandleFunc("PUT /api/nozzles/wear-rules", s.handleSetWearRules)
}

// handleWearRules lists the filaments that wear nozzles faster.
func (s *Server) handleWearRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.WearRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

// handleSetWearRules replaces them: [{match, factor}].
func (s *Server) handleSetWearRules(w http.ResponseWriter, r *http.Request) {
	var rules []store.WearRule
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rules); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetWearRules(r.Context(), rules); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.handleWearRules(w, r)
}

// nozzleInput is what a person says about a nozzle.
type nozzleInput struct {
	Extruder int     `json:"extruder"`
	Diameter float64 `json:"diameter"`
	Type     string  `json:"type"`
	Note     string  `json:"note"`
	LimitH   float64 `json:"limit_h"`
	LimitKg  float64 `json:"limit_kg"`
	// InstalledAt: when it was put on (empty = now); lets a person record the
	// nozzle that is already on the printer.
	InstalledAt string `json:"installed_at"`
	// PurchaseItemID: the purchase line it came from (0 = not said).
	PurchaseItemID int64 `json:"purchase_item_id"`
}

func (in *nozzleInput) check() error {
	in.Type, in.Note = strings.TrimSpace(in.Type), strings.TrimSpace(in.Note)
	switch {
	case in.Diameter <= 0 || in.Diameter > 2:
		return errors.New("the diameter must be between 0 and 2 mm")
	case len(in.Type) > 100 || len(in.Note) > 500:
		return errors.New("type or note too long")
	case in.LimitH < 0 || in.LimitKg < 0 || in.LimitH > 1e6 || in.LimitKg > 1e4:
		return errors.New("limits must be 0 (none) or positive")
	}
	return nil
}

// purchaseLineOK checks that a plate or nozzle points at a purchase line of
// its kind (0 = none); on a bad one it answers the request.
func (s *Server) purchaseLineOK(w http.ResponseWriter, r *http.Request, id int64, kind string) bool {
	if id == 0 {
		return true
	}
	k, err := s.store.PurchaseItemKind(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if k != kind {
		writeError(w, http.StatusBadRequest, "the purchase line is not a "+kind)
		return false
	}
	return true
}

// handleAllNozzles lists the nozzles of all printers with the work they did.
func (s *Server) handleAllNozzles(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.AllNozzles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleNozzles lists the nozzles of a printer with the work they did.
func (s *Server) handleNozzles(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Nozzles(r.Context(), r.PathValue("id"))
	if err == nil {
		err = s.store.NozzleWork(r.Context(), list)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleNozzleInstall records a nozzle put on an extruder; the one there before is taken off.
func (s *Server) handleNozzleInstall(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, ok := s.hub.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var in nozzleInput
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {extruder, diameter, type}")
		return
	}
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.purchaseLineOK(w, r, in.PurchaseItemID, "nozzle") {
		return
	}
	if len(st.Extruders) > 0 {
		known := false
		for _, e := range st.Extruders {
			known = known || e.ID == in.Extruder
		}
		if !known {
			writeError(w, http.StatusBadRequest, "the printer has no such extruder")
			return
		}
	} else if in.Extruder != 0 && in.Extruder != 1 {
		// Not known while the printer is offline: one or two nozzles.
		writeError(w, http.StatusBadRequest, "no such extruder")
		return
	}
	at := time.Now()
	if in.InstalledAt != "" {
		t, err := time.Parse(time.RFC3339, in.InstalledAt)
		if err != nil || t.After(at.Add(time.Minute)) {
			writeError(w, http.StatusBadRequest, "installed_at must be a past time (RFC 3339)")
			return
		}
		at = t
	}
	n := &store.Nozzle{PrinterID: id, Extruder: in.Extruder, Diameter: in.Diameter, Type: in.Type, Note: in.Note,
		LimitH: in.LimitH, LimitKg: in.LimitKg, InstalledAt: at, PurchaseItemID: in.PurchaseItemID}
	if err := s.store.InstallNozzle(r.Context(), n); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("nozzle installed", "printer", id, "extruder", n.Extruder, "diameter", n.Diameter, "type", n.Type, "at", at)
	writeJSON(w, http.StatusOK, n)
}

func nozzleID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("nid"), 10, 64)
	return id, err == nil
}

// handleNozzleUpdate corrects type, diameter, note and limits of a nozzle.
func (s *Server) handleNozzleUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := nozzleID(r)
	var in nozzleInput
	if !ok || json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {diameter, type, note, limit_h, limit_kg}")
		return
	}
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.purchaseLineOK(w, r, in.PurchaseItemID, "nozzle") {
		return
	}
	err := s.store.UpdateNozzle(r.Context(), store.Nozzle{ID: id, Diameter: in.Diameter, Type: in.Type, Note: in.Note,
		LimitH: in.LimitH, LimitKg: in.LimitKg, PurchaseItemID: in.PurchaseItemID})
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "nozzle not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleNozzleRemove takes a nozzle off without putting another one on.
func (s *Server) handleNozzleRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := nozzleID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad nozzle id")
		return
	}
	err := s.store.RemoveNozzle(r.Context(), id, time.Now())
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "nozzle not found or already taken off")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
