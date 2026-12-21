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

func (s *Server) consumableRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/consumables", s.handleConsumables)
	mux.HandleFunc("GET /api/printers/{id}/consumables", s.handleConsumables)
	mux.HandleFunc("POST /api/printers/{id}/consumables", s.handleConsumableInstall)
	mux.HandleFunc("PUT /api/consumables/{cid}", s.handleConsumableUpdate)
	mux.HandleFunc("POST /api/consumables/{cid}/remove", s.handleConsumableRemove)
	mux.HandleFunc("DELETE /api/consumables/{cid}", s.handleConsumableDelete)
}

// consumableInput is what a person says about a consumable.
type consumableInput struct {
	Name    string  `json:"name"`
	OnSlot  bool    `json:"on_slot"`
	Unit    int     `json:"unit"`
	Slot    int     `json:"slot"`
	Note    string  `json:"note"`
	LimitH  float64 `json:"limit_h"`
	LimitKg float64 `json:"limit_kg"`
	// InstalledAt: when it was put on (empty = now).
	InstalledAt    string `json:"installed_at"`
	PurchaseItemID int64  `json:"purchase_item_id"`
}

func (in *consumableInput) check() error {
	in.Name, in.Note = strings.Join(strings.Fields(in.Name), " "), strings.TrimSpace(in.Note)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		return errors.New("name the part (up to 80 letters)")
	case len(in.Note) > 500:
		return errors.New("note too long")
	case in.LimitH < 0 || in.LimitKg < 0 || in.LimitH > 1e6 || in.LimitKg > 1e5:
		return errors.New("limits must be 0 (none) or positive")
	case in.OnSlot && (in.Unit < 0 || in.Slot < 0):
		return errors.New("a part of a slot needs an AMS slot")
	}
	return nil
}

// handleConsumables lists the consumables of a printer (or of all) with their work.
func (s *Server) handleConsumables(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Consumables(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleConsumableInstall records a part put on; the one of the same name
// (and slot) there before is taken off. Limits not given are carried over
// from it.
func (s *Server) handleConsumableInstall(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.hub.Get(id); !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var in consumableInput
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.purchaseLineOK(w, r, in.PurchaseItemID, store.ItemPart) {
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
	c := &store.Consumable{PrinterID: id, Name: in.Name, OnSlot: in.OnSlot, Unit: in.Unit, Slot: in.Slot, Note: in.Note,
		LimitH: in.LimitH, LimitKg: in.LimitKg, InstalledAt: at, PurchaseItemID: in.PurchaseItemID}
	if c.LimitH == 0 && c.LimitKg == 0 {
		if old, err := s.store.LastConsumable(r.Context(), id, c.Name, c.OnSlot, c.Unit, c.Slot); err == nil && old != nil {
			c.LimitH, c.LimitKg = old.LimitH, old.LimitKg
		}
	}
	if err := s.store.InstallConsumable(r.Context(), c); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("consumable installed", "printer", id, "name", c.Name, "slot", c.OnSlot, "unit", c.Unit, "slot_no", c.Slot, "at", at)
	writeJSON(w, http.StatusOK, c)
}

func consumableID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	return id, err == nil
}

func consumableResult(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "no such part (or already taken off)")
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleConsumableUpdate corrects name, note, limits and the purchase line.
func (s *Server) handleConsumableUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := consumableID(r)
	var in consumableInput
	if !ok || json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {name, note, limit_h, limit_kg, purchase_item_id}")
		return
	}
	in.OnSlot = false
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.purchaseLineOK(w, r, in.PurchaseItemID, store.ItemPart) {
		return
	}
	consumableResult(w, s.store.UpdateConsumable(r.Context(), store.Consumable{ID: id, Name: in.Name, Note: in.Note,
		LimitH: in.LimitH, LimitKg: in.LimitKg, PurchaseItemID: in.PurchaseItemID}))
}

// handleConsumableRemove takes a part off without a new one.
func (s *Server) handleConsumableRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := consumableID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	consumableResult(w, s.store.RemoveConsumable(r.Context(), id, time.Now()))
}

// handleConsumableDelete forgets a record made by mistake.
func (s *Server) handleConsumableDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := consumableID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	consumableResult(w, s.store.DeleteConsumable(r.Context(), id))
}
