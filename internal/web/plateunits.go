package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/store"
)

func (s *Server) plateUnitRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plate-units", s.handlePlateUnits)
	mux.HandleFunc("POST /api/plate-units", s.handlePlateUnitAdd)
	mux.HandleFunc("PUT /api/plate-units/{id}", s.handlePlateUnitEdit)
	mux.HandleFunc("POST /api/plate-units/{id}/retire", s.handlePlateUnitRetire)
	mux.HandleFunc("POST /api/plate-units/{id}/restore", s.handlePlateUnitRestore)
	mux.HandleFunc("DELETE /api/plate-units/{id}", s.handlePlateUnitDelete)
}

// plateUnitView is a plate with what it printed and where it is now.
type plateUnitView struct {
	store.PlateUnit
	TypeName  string          `json:"type_name"`
	Use       *store.PlateUse `json:"use,omitempty"`
	OnPrinter string          `json:"on_printer,omitempty"`
	OnSide    int             `json:"on_side,omitempty"`
}

// plateTypeLife is how long the thrown away plates of a type lasted.
type plateTypeLife struct {
	Type     string  `json:"type"`
	TypeName string  `json:"type_name"`
	Retired  int     `json:"retired"`
	Prints   float64 `json:"prints"` // average per plate
	Hours    float64 `json:"hours"`
	Days     float64 `json:"days"`
}

func (s *Server) handlePlateUnits(w http.ResponseWriter, r *http.Request) {
	units, err := s.store.PlateUnits(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	uses, err := s.store.PlateUses(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	on := map[int64][2]any{}
	for _, st := range s.hub.Snapshot() {
		if st.Plate != nil && st.Plate.Unit > 0 {
			on[st.Plate.Unit] = [2]any{st.ID, st.Plate.Side}
		}
	}
	out := make([]plateUnitView, 0, len(units))
	life := map[string]*plateTypeLife{}
	for _, u := range units {
		v := plateUnitView{PlateUnit: u, TypeName: plates.Name(u.Type), Use: uses[u.ID]}
		if o, ok := on[u.ID]; ok {
			v.OnPrinter, v.OnSide = o[0].(string), o[1].(int)
		}
		out = append(out, v)
		if !u.RetiredAt.IsZero() {
			l := life[u.Type]
			if l == nil {
				l = &plateTypeLife{Type: u.Type, TypeName: v.TypeName}
				life[u.Type] = l
			}
			l.Retired++
			l.Days += u.RetiredAt.Sub(u.AddedAt).Hours() / 24
			if v.Use != nil {
				l.Prints += float64(v.Use.Total.Prints)
				l.Hours += v.Use.Total.Hours
			}
		}
	}
	lives := []plateTypeLife{}
	for _, l := range life {
		n := float64(l.Retired)
		l.Prints, l.Hours, l.Days = l.Prints/n, l.Hours/n, l.Days/n
		lives = append(lives, *l)
	}
	sort.Slice(lives, func(a, b int) bool { return lives[a].TypeName < lives[b].TypeName })
	writeJSON(w, http.StatusOK, map[string]any{"units": out, "life": lives})
}

// plateUnitInput reads and checks a plate from the request.
func plateUnitInput(r *http.Request) (store.PlateUnit, string) {
	var in store.PlateUnit
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		return in, "need {type, name, sides, home_printer, mark, note}"
	}
	in.Name, in.Mark, in.Note = strings.TrimSpace(in.Name), strings.TrimSpace(in.Mark), strings.TrimSpace(in.Note)
	if in.Name == "" {
		return in, "give the plate a name (e.g. S1)"
	}
	if in.Sides != 1 {
		in.Sides = 2
	}
	return in, ""
}

func (s *Server) handlePlateUnitAdd(w http.ResponseWriter, r *http.Request) {
	in, msg := plateUnitInput(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if _, ok := plates.Get(in.Type); !ok {
		writeError(w, http.StatusBadRequest, "unknown plate type")
		return
	}
	if !s.purchaseLineOK(w, r, in.PurchaseItemID, "plate") {
		return
	}
	in.ID = 0
	if err := s.store.AddPlateUnit(r.Context(), &in); err != nil {
		writeError(w, plateUnitErrCode(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handlePlateUnitEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	in, msg := plateUnitInput(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !s.purchaseLineOK(w, r, in.PurchaseItemID, "plate") {
		return
	}
	in.ID = id
	if err := s.store.UpdatePlateUnit(r.Context(), in); err != nil {
		writeError(w, plateUnitErrCode(err), err.Error())
		return
	}
	s.plateUnitChanged(r, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePlateUnitRetire(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if err := s.store.RetirePlateUnit(r.Context(), id, time.Now(), strings.TrimSpace(in.Reason)); err != nil {
		writeError(w, plateUnitErrCode(err), err.Error())
		return
	}
	s.plateUnitChanged(r, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePlateUnitRestore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.store.RetirePlateUnit(r.Context(), id, time.Time{}, ""); err != nil {
		writeError(w, plateUnitErrCode(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePlateUnitDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.store.DeletePlateUnit(r.Context(), id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.plateUnitChanged(r, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) plateUnitChanged(r *http.Request, id int64) {
	if s.plates != nil {
		s.plates.UnitChanged(r.Context(), id)
	}
}

func plateUnitErrCode(err error) int {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return http.StatusNotFound
	case errors.Is(err, store.ErrMarkTaken):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}
