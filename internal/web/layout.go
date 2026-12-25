package web

import (
	"encoding/json"
	"net/http"
	"regexp"
)

// layoutPages are the pages whose blocks a person can arrange. The layout
// belongs to the page, not to what it shows: one for all printers,
// one for all projects. The names are those the pages give to Blocks.svelte.
var layoutPages = map[string]bool{
	"printer": true, "project": true,
	"stock": true, "spools": true, "plates": true, "nozzles": true, "consumables": true, "service": true,
	"report-month": true, "report-filament": true, "report-calendar": true,
	"report-downtime": true, "report-failures": true, "report-estimates": true,
}

const layoutKey = "layout." // + page

// layoutBlock is a block of a page, in the order shown.
type layoutBlock struct {
	ID     string `json:"id"`
	Width  int    `json:"width"` // columns, 1 to 3
	Closed bool   `json:"closed,omitempty"`
}

var blockID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func goodLayout(l []layoutBlock) bool {
	seen := map[string]bool{}
	for _, b := range l {
		if !blockID.MatchString(b.ID) || seen[b.ID] || b.Width < 1 || b.Width > 3 {
			return false
		}
		seen[b.ID] = true
	}
	return len(l) <= 50
}

// handleLayout answers the saved layout of a page; empty = the page's own.
func (s *Server) handleLayout(w http.ResponseWriter, r *http.Request) {
	page := r.PathValue("page")
	if !layoutPages[page] {
		writeError(w, http.StatusNotFound, "no such page")
		return
	}
	v, err := s.store.Setting(r.Context(), layoutKey+page)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	l := []layoutBlock{}
	if v != "" && (json.Unmarshal([]byte(v), &l) != nil || !goodLayout(l)) {
		l = []layoutBlock{}
	}
	writeJSON(w, http.StatusOK, l)
}

// handleSaveLayout keeps the layout of a page; an empty list brings the page's own back.
func (s *Server) handleSaveLayout(w http.ResponseWriter, r *http.Request) {
	page := r.PathValue("page")
	if !layoutPages[page] {
		writeError(w, http.StatusNotFound, "no such page")
		return
	}
	l := []layoutBlock{}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&l) != nil || !goodLayout(l) {
		writeError(w, http.StatusBadRequest, "need [{id, width (1 to 3), closed}]")
		return
	}
	v := ""
	if len(l) > 0 {
		b, _ := json.Marshal(l)
		v = string(b)
	}
	if err := s.store.SetSetting(r.Context(), layoutKey+page, v); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
