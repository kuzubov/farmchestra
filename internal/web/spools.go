package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/chips"
	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/spools"
)

// UseSpools serves the filament counted by spool.
func (s *Server) UseSpools(x *spools.Service) { s.spools = x }

func (s *Server) spoolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spools", s.handleSpools)
	mux.HandleFunc("GET /api/spools/{uuid}/uses", s.handleSpoolUses)
	mux.HandleFunc("PATCH /api/spools/{uuid}", s.handleSpoolEdit)
	mux.HandleFunc("PUT /api/printers/{id}/slots/spool", s.handleSpoolPick)
	mux.HandleFunc("GET /api/leftovers", s.handleLeftovers)
	mux.HandleFunc("POST /api/printers/{id}/leftovers", s.handleLeftoversStart)
	mux.HandleFunc("PATCH /api/printers/{id}/leftovers", s.handleLeftoversChange)
	mux.HandleFunc("DELETE /api/printers/{id}/leftovers", s.handleLeftoversEnd)
}

// spoolSlots tells printers what is in their slots for the leftovers mode.
type spoolSlots struct {
	s    *Server
	busy func(id string) bool
}

// SpoolSlots returns the slot writer of the leftovers mode; busy tells whether
// the farm is doing something else with a printer.
func (s *Server) SpoolSlots(busy func(id string) bool) spools.Slots { return &spoolSlots{s, busy} }

func (x *spoolSlots) SlotsBusy(id string) bool { return x.busy(id) }

// SetSlotAs describes a slot, also one whose spool has a chip.
func (x *spoolSlots) SetSlotAs(ctx context.Context, id string, unit, slot int, profile, typ, color string) error {
	d, ok := x.s.fleet.Driver(id)
	if !ok {
		return printer.ErrOffline
	}
	setter, ok := d.(printer.SlotSetter)
	if !ok {
		return printer.ErrUnsupported
	}
	st, _ := x.s.hub.Get(id)
	set := printer.SlotSetting{Unit: unit, Slot: slot, ProfileID: profile, Type: typ, Color: colorlab.Code(color)}
	if st.Brand == "bambu" {
		f, ok := x.s.filaments[profile]
		if !ok {
			return errors.New("unknown filament preset " + profile)
		}
		set.Type, set.NozzleMin, set.NozzleMax = f.Type, f.NozzleMin, f.NozzleMax
	} else if set.ProfileID == "" && x.s.operator != nil {
		if set.ProfileID = x.s.operator.CrealityCode(typ); set.ProfileID == "" {
			return errors.New("the farm does not know the printer's code for " + typ + " yet: set such a spool once on the printer screen")
		}
	}
	for _, t := range st.Trays {
		for _, e := range st.Extruders {
			if t.Unit == unit && t.Slot == slot && e.ID == t.Extruder {
				set.NozzleDiameter = e.NozzleDiameter
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return x.s.hub.WriteSlot(ctx, id, setter, set)
}

// ClearSlot has the printer forget its description of a slot.
func (x *spoolSlots) ClearSlot(ctx context.Context, id string, unit, slot int) error {
	d, ok := x.s.fleet.Driver(id)
	if !ok {
		return printer.ErrOffline
	}
	c, ok := d.(printer.SlotClearer)
	if !ok {
		return printer.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return c.ClearSlot(ctx, unit, slot)
}

// ChipsPending: chips of the printer are being read or still to read.
func (x *spoolSlots) ChipsPending(id string) bool { return x.s.chips != nil && x.s.chips.Pending(id) }

// ReadSlot has the printer read the chip in a slot again.
func (x *spoolSlots) ReadSlot(ctx context.Context, id string, unit, slot int) error {
	if x.s.chips == nil {
		return printer.ErrUnsupported
	}
	_, err := x.s.chips.Read(ctx, id, chips.Slot{Unit: unit, Slot: slot})
	return err
}

// handleLeftovers lists the printers in leftovers mode.
func (s *Server) handleLeftovers(w http.ResponseWriter, r *http.Request) {
	if s.spoolsReady(w) {
		writeJSON(w, http.StatusOK, s.spools.Leftovers())
	}
}

// handleLeftoversStart turns the mode on ({type, color, profile_id, slots:
// [{unit, slot, filament}], next: [filament]}).
func (s *Server) handleLeftoversStart(w http.ResponseWriter, r *http.Request) {
	if !s.spoolsReady(w) {
		return
	}
	var b struct {
		Type      string               `json:"type"`
		Color     string               `json:"color"`
		ProfileID string               `json:"profile_id"`
		Slots     []spools.SlotContent `json:"slots"`
		Next      []spools.Filament    `json:"next"`
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil {
		writeError(w, http.StatusBadRequest, "need {type, color, profile_id, slots, next}")
		return
	}
	id := r.PathValue("id")
	st, _ := s.hub.Get(id)
	if st.Brand == "bambu" {
		if f, ok := s.filaments[b.ProfileID]; !ok || !strings.EqualFold(f.Type, b.Type) {
			writeError(w, http.StatusBadRequest, "need a filament preset of this material")
			return
		}
	} else {
		b.ProfileID = "" // the printer's own code of the material
	}
	s.leftoversDone(w, s.spools.StartLeftovers(r.Context(), id, b.Type, b.Color, b.ProfileID, b.Slots, b.Next))
}

// handleLeftoversChange replaces the plan or corrects a slot ({next}, {slot:
// {unit, slot, filament}}).
func (s *Server) handleLeftoversChange(w http.ResponseWriter, r *http.Request) {
	if !s.spoolsReady(w) {
		return
	}
	var b struct {
		Next *[]spools.Filament  `json:"next"`
		Slot *spools.SlotContent `json:"slot"`
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Next == nil && b.Slot == nil {
		writeError(w, http.StatusBadRequest, "need {next} or {slot}")
		return
	}
	s.leftoversDone(w, s.spools.ChangeLeftovers(r.Context(), r.PathValue("id"), b.Next, b.Slot))
}

// handleLeftoversEnd turns the mode off, after the running print.
func (s *Server) handleLeftoversEnd(w http.ResponseWriter, r *http.Request) {
	if s.spoolsReady(w) {
		s.leftoversDone(w, s.spools.EndLeftovers(r.Context(), r.PathValue("id")))
	}
}

func (s *Server) leftoversDone(w http.ResponseWriter, err error) {
	if err != nil {
		spoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func spoolError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, spools.ErrNoSpool), errors.Is(err, spools.ErrNoRun):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, spools.ErrNoSlot), errors.Is(err, spools.ErrBad),
		errors.Is(err, spools.ErrFilament), errors.Is(err, spools.ErrSides):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, spools.ErrEmpty), errors.Is(err, spools.ErrChip), errors.Is(err, spools.ErrInUse),
		errors.Is(err, spools.ErrRunOn), errors.Is(err, spools.ErrPrinting):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, spools.ErrOff):
		writeError(w, http.StatusServiceUnavailable, err.Error())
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
