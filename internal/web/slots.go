package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/operator"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// UseFilaments sets Bambu Studio's system filaments (by filament id).
func (s *Server) UseFilaments(f map[string]presets.SystemFilament) { s.filaments = f }

// handleFilaments lists the filaments a slot can be set to, by name.
func (s *Server) handleFilaments(w http.ResponseWriter, r *http.Request) {
	out := make([]presets.SystemFilament, 0, len(s.filaments))
	for _, f := range s.filaments {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, out)
}

var hexColor = regexp.MustCompile(`^[0-9A-Fa-f]{6}$`)

// handleSetSlot tells the printer what filament an AMS slot holds, as a person
// does on the printer's screen. Spools with a tag are named by the tag and
// cannot be set. The slot counts as set when the printer reports it. A
// printer that prints is told when the print is over (202, pending). On a
// Creality CFS profile_id is the material code the printer uses (e.g.
// "001001") and type the material; without profile_id the code learned
// from the printer's slots for that material is used.
func (s *Server) handleSetSlot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, ok := s.fleet.Driver(id)
	if !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var req struct {
		Unit      int    `json:"unit"`
		Slot      int    `json:"slot"`
		ProfileID string `json:"profile_id"`
		Color     string `json:"color"`
		Type      string `json:"type"`  // Creality: the material
		Label     string `json:"label"` // what the person chose, for the pending list
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Color = strings.TrimPrefix(strings.TrimSpace(req.Color), "#")
	if !hexColor.MatchString(req.Color) {
		writeError(w, http.StatusBadRequest, "color must be RRGGBB")
		return
	}
	st, _ := s.hub.Get(id)
	if st.Brand != "bambu" && strings.TrimSpace(req.ProfileID) == "" && strings.TrimSpace(req.Type) != "" && s.operator != nil {
		// Creality: the material's code, as the farm learned it from the slots.
		req.ProfileID = s.operator.CrealityCode(req.Type)
		if req.ProfileID == "" {
			writeError(w, http.StatusBadRequest, "the farm does not know the printer's code for "+strings.TrimSpace(req.Type)+
				" yet: set a "+strings.TrimSpace(req.Type)+" spool once on the printer screen, then the farm can set it")
			return
		}
	}
	f, ok := s.filaments[req.ProfileID]
	switch {
	case st.Brand != "bambu" && strings.TrimSpace(req.Type) != "":
		// Creality: the driver checks the material code.
		f = presets.SystemFilament{ID: strings.TrimSpace(req.ProfileID), Name: strings.TrimSpace(req.Type),
			Type: strings.TrimSpace(req.Type)}
	case !ok:
		writeError(w, http.StatusBadRequest, "unknown filament id (Bambu Studio not found or no such filament)")
		return
	}
	var tray *printer.Tray
	for i := range st.Trays {
		if t := &st.Trays[i]; t.Unit == req.Unit && t.Slot == req.Slot && t.Unit >= 0 {
			tray = t
		}
	}
	switch {
	case tray == nil:
		writeError(w, http.StatusBadRequest, "no such AMS slot")
		return
	case tray.Empty:
		writeError(w, http.StatusConflict, "the slot is empty")
		return
	case tray.RFID:
		writeError(w, http.StatusConflict, "the spool has a tag: the printer reads what it is")
		return
	}
	setter, ok := d.(printer.SlotSetter)
	if !ok {
		writeError(w, http.StatusNotImplemented, printer.ErrUnsupported.Error())
		return
	}
	diameter := 0.0
	for _, e := range st.Extruders {
		if e.ID == tray.Extruder {
			diameter = e.NozzleDiameter
		}
	}
	setting := printer.SlotSetting{Unit: req.Unit, Slot: req.Slot, ProfileID: f.ID, Type: f.Type,
		Color: strings.ToUpper(req.Color), NozzleMin: f.NozzleMin, NozzleMax: f.NozzleMax, NozzleDiameter: diameter}
	if operator.Busy(st) && s.operator != nil {
		label := strings.TrimSpace(req.Label)
		if label == "" {
			label = f.Name
		}
		s.operator.SetLater(id, label, setting)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "pending": true,
			"message": "the printer prints: the slot is set when the print is over"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	err := setter.SetSlot(ctx, setting)
	s.log.Info("slot set", "printer", id, "unit", req.Unit, "slot", req.Slot, "filament", f.Name, "color", setting.Color, "err", err)
	var rej *printer.RejectedError
	switch {
	case err == nil:
		s.hub.MarkSlotNamed(id, req.Unit, req.Slot, 0)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "confirmed": true})
	case errors.Is(err, printer.ErrNoAck):
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "confirmed": false, "message": err.Error()})
	case errors.Is(err, printer.ErrUnsupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	case errors.Is(err, printer.ErrOffline):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.As(err, &rej):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

// handleDropPendingSlot forgets a slot setting kept for after the print
// (?unit=&slot=).
func (s *Server) handleDropPendingSlot(w http.ResponseWriter, r *http.Request) {
	unit, err1 := strconv.Atoi(r.URL.Query().Get("unit"))
	slot, err2 := strconv.Atoi(r.URL.Query().Get("slot"))
	if err1 != nil || err2 != nil || s.operator == nil {
		writeError(w, http.StatusBadRequest, "need unit and slot")
		return
	}
	s.operator.DropLater(r.PathValue("id"), unit, slot)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
