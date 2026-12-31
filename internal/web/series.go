package web

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/kuzubov/farmchestra/internal/queue"
)

func (s *Server) seriesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/series", s.handleSeries)
	mux.HandleFunc("POST /api/series", s.handleSeriesCreate)
	mux.HandleFunc("POST /api/series/forecast", s.handleSeriesForecast)
	mux.HandleFunc("GET /api/series/scrap", s.handleSeriesScrap)
	mux.HandleFunc("PUT /api/series/{id}", s.handleSeriesUpdate)
	mux.HandleFunc("DELETE /api/series/{id}", s.handleSeriesDelete)
}

// handleSeries lists the series, newest first, with their rows.
func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	list, err := s.queue.SeriesList(r.Context())
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleSeriesCreate adds {name, notes, only_printers, rows}.
func (s *Server) handleSeriesCreate(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var in queue.SeriesInput
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {name, rows: [{project_id, variant, pieces}]}")
		return
	}
	rows, err := s.queue.CreateSeries(r.Context(), in)
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": rows[0].SeriesID, "rows": rows})
}

// handleSeriesForecast tells for {project_id, variant, pieces, per_plate,
// spare, only_printers, before} how many copies fit on the plates of the printers and
// when the row would be done with 1, 2, ... copies on a plate.
func (s *Server) handleSeriesForecast(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var in queue.ForecastInput
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {project_id, variant, pieces}")
		return
	}
	f, err := s.queue.Forecast(r.Context(), in)
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// handleSeriesScrap tells how many products of a variant came out bad in its
// last series (?project=&variant=).
func (s *Server) handleSeriesScrap(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	project, err := strconv.ParseInt(r.URL.Query().Get("project"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "need project")
		return
	}
	sc, err := s.queue.Scrap(r.Context(), project, r.URL.Query().Get("variant"))
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func seriesID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad series id")
		return 0, false
	}
	return id, true
}

// handleSeriesUpdate saves {name, notes, status}.
func (s *Server) handleSeriesUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := seriesID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	var in queue.SeriesInput
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {name, notes, status}")
		return
	}
	if err := s.queue.UpdateSeries(r.Context(), id, in); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSeriesDelete removes a series with nothing printing.
func (s *Server) handleSeriesDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := seriesID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	if err := s.queue.DeleteSeries(r.Context(), id); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
