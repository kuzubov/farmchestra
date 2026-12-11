package web

import (
	"encoding/json"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/launch"
)

func (s *Server) screenPictureRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/print/screen-picture", s.handleScreenPicture)
	mux.HandleFunc("PUT /api/print/screen-picture", s.handleScreenPictureSave)
}

// handleScreenPicture answers {source}: "farm" (the farm draws the picture
// printers show in the colours of the loaded spools) or "slicer".
func (s *Server) handleScreenPicture(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.Setting(r.Context(), launch.ScreenPictureKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if v != "slicer" {
		v = "farm"
	}
	writeJSON(w, http.StatusOK, map[string]string{"source": v})
}

// handleScreenPictureSave sets {source}.
func (s *Server) handleScreenPictureSave(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Source string `json:"source"`
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil || (b.Source != "farm" && b.Source != "slicer") {
		writeError(w, http.StatusBadRequest, `need {source: "farm" | "slicer"}`)
		return
	}
	if err := s.store.SetSetting(r.Context(), launch.ScreenPictureKey, b.Source); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
