package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/kuzubov/farmchestra/internal/camera"
)

// UseCamera enables the printer camera endpoints.
func (s *Server) UseCamera(c *camera.Manager) { s.camera = c }

func (s *Server) cameraRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/printers/{id}/camera/snapshot", s.handleSnapshot)
	mux.HandleFunc("GET /api/printers/{id}/camera/live", s.handleLive)
	mux.HandleFunc("GET /api/camera/settings", s.handleCameraSettings)
	mux.HandleFunc("PUT /api/camera/settings", s.handleCameraSettingsSave)
}

// CameraLiveKey is the settings key of the live view options (JSON).
const CameraLiveKey = "camera_live"

// handleCameraSettings answers the live view options and the choices.
func (s *Server) handleCameraSettings(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		writeError(w, http.StatusNotFound, "cameras are not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"live": s.camera.LiveOptions(), "widths": camera.LiveWidths,
		"ffmpeg": s.camera.FFmpeg() != ""})
}

// handleCameraSettingsSave sets {width, fps} of live views.
func (s *Server) handleCameraSettingsSave(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		writeError(w, http.StatusNotFound, "cameras are not available")
		return
	}
	var o camera.LiveOptions
	if json.NewDecoder(r.Body).Decode(&o) != nil {
		writeError(w, http.StatusBadRequest, "need {width, fps}")
		return
	}
	if err := s.camera.SetLive(o); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, _ := json.Marshal(o)
	if err := s.store.SetSetting(r.Context(), CameraLiveKey, string(b)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// cameraReady refuses printers that are offline (their camera cannot answer).
func (s *Server) cameraReady(w http.ResponseWriter, id string) bool {
	if s.camera == nil {
		writeError(w, http.StatusNotFound, "cameras are not available")
		return false
	}
	st, ok := s.hub.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return false
	}
	if !st.Online {
		writeError(w, http.StatusServiceUnavailable, "the printer is offline")
		return false
	}
	return true
}

func cameraError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, camera.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, camera.ErrBusy):
		writeError(w, http.StatusTooManyRequests, err.Error())
	default:
		writeError(w, http.StatusServiceUnavailable, err.Error())
	}
}

// handleSnapshot answers one JPEG from the printer's camera.
func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if !s.cameraReady(w, r.PathValue("id")) {
		return
	}
	jpeg, at, err := s.camera.Snapshot(r.Context(), r.PathValue("id"))
	if err != nil {
		cameraError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(jpeg)))
	w.Header().Set("Last-Modified", at.UTC().Format(http.TimeFormat))
	_, _ = w.Write(jpeg)
}

// handleLive streams the printer's camera as MJPEG until the viewer closes it.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	if !s.cameraReady(w, r.PathValue("id")) {
		return
	}
	if err := s.camera.Live(r.Context(), r.PathValue("id"), w); err != nil {
		if w.Header().Get("Content-Type") == "" {
			cameraError(w, err)
			return
		}
		s.log.Info("camera live view ended", "printer", r.PathValue("id"), "err", err)
	}
}
