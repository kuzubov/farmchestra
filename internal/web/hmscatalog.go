package web

import (
	"errors"
	"io"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/hms"
)

// UseCatalog sets the error code catalog shown and imported in Settings.
func (s *Server) UseCatalog(c *hms.Catalog) { s.catalog = c }

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "no error code catalog")
		return
	}
	writeJSON(w, http.StatusOK, s.catalog.Info())
}

// handleImportCatalog takes a catalog file as the request body.
func (s *Server) handleImportCatalog(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "no error code catalog")
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "the file is too big or could not be read")
		return
	}
	if err := s.catalog.Import(b); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hms.ErrNotNewer) {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.catalog.Info())
}
