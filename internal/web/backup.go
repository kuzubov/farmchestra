package web

import (
	"encoding/json"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/backup"
)

// UseBackup enables the database backup endpoints.
func (s *Server) UseBackup(b *backup.Manager) { s.backup = b }

func (s *Server) backupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/server/backups", s.handleBackups)
	mux.HandleFunc("PUT /api/server/backups/settings", s.handleBackupSettings)
	mux.HandleFunc("POST /api/server/backups", s.handleBackupNow)
}

// handleBackups reports the backup settings, the schedule and the copies.
func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	if s.backup == nil {
		writeError(w, http.StatusNotFound, "not available")
		return
	}
	st, err := s.backup.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleBackupSettings stores {enabled, time "HH:MM", keep}.
func (s *Server) handleBackupSettings(w http.ResponseWriter, r *http.Request) {
	var req backup.Settings
	if s.backup == nil || json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {enabled, time, keep}")
		return
	}
	if _, err := s.backup.SaveSettings(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.handleBackups(w, r)
}

// handleBackupNow makes a copy of the database right away.
func (s *Server) handleBackupNow(w http.ResponseWriter, r *http.Request) {
	if s.backup == nil {
		writeError(w, http.StatusNotFound, "not available")
		return
	}
	c, err := s.backup.BackupNow(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, c)
}
