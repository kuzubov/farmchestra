package web

import (
	"errors"
	"io"
	"net/http"

	"github.com/kuzubov/farmchestra/internal/hms"
)

// UseCatalog sets the error code catalog shown and imported in Settings.
func (s *Server) UseCatalog(c *hms.Catalog) { s.catalog = c }

type catalogInfo struct {
	hms.CatalogInfo
	Creality hms.CrealityInfo `json:"creality"`
}

func (s *Server) catalogInfo() catalogInfo {
	return catalogInfo{s.catalog.Info(), s.catalog.CrealityInfo()}
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "no error code catalog")
		return
	}
	writeJSON(w, http.StatusOK, s.catalogInfo())
}

// handleDownloadCatalog has the server get the error texts from Bambu Lab, or
// with ?of=creality those of Creality: the one thing it does on the internet,
// only at this request of a person.
func (s *Server) handleDownloadCatalog(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "no error code catalog")
		return
	}
	var err error
	switch of := r.URL.Query().Get("of"); of {
	case "", "bambu":
		err = s.catalog.Download(r.Context())
	case "creality":
		err = s.catalog.DownloadCreality(r.Context())
	default:
		writeError(w, http.StatusBadRequest, "no error codes to download for "+of)
		return
	}
	if err != nil && !errors.Is(err, hms.ErrNotNewer) {
		s.log.Warn("hms catalog download", "err", err)
		msg := err.Error()
		if errors.Is(err, hms.ErrDownload) {
			msg = hms.ErrDownload.Error()
		}
		writeError(w, http.StatusBadGateway, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": err == nil, "catalog": s.catalogInfo()})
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
	writeJSON(w, http.StatusOK, s.catalogInfo())
}
