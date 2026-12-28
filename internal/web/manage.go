package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kuzubov/farmchestra/internal/manage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// UseManage serves purchases, filament stock and reports.
func (s *Server) UseManage(m *manage.Manager) { s.manage = m }

func (s *Server) manageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/manage/purchases", s.handlePurchases)
	mux.HandleFunc("POST /api/manage/purchases", s.handlePurchaseSave)
	mux.HandleFunc("PUT /api/manage/purchases/{id}", s.handlePurchaseSave)
	mux.HandleFunc("DELETE /api/manage/purchases/{id}", s.handlePurchaseDelete)
	mux.HandleFunc("GET /api/manage/stock", s.handleStock)
	mux.HandleFunc("POST /api/manage/stock/cover", s.handleStockCover)
	mux.HandleFunc("POST /api/manage/stock/counts", s.handleCountAdd)
	mux.HandleFunc("DELETE /api/manage/stock/counts/{id}", s.handleCountDelete)
	mux.HandleFunc("POST /api/manage/stock/writeoffs", s.handleWriteOff)
	mux.HandleFunc("DELETE /api/manage/stock/writeoffs/{id}", s.handleWriteOffDelete)
	mux.HandleFunc("GET /api/manage/report", s.handleReport)
	mux.HandleFunc("GET /api/manage/hours", s.handleHours)
	mux.HandleFunc("GET /api/manage/cost", s.handleCost)
	mux.HandleFunc("GET /api/manage/downtime", s.handlePeriodReport(func(ctx context.Context, from, to time.Time) (any, error) {
		return s.manage.Downtime(ctx, from, to)
	}))
	mux.HandleFunc("GET /api/manage/failures", s.handlePeriodReport(func(ctx context.Context, from, to time.Time) (any, error) {
		return s.manage.Failures(ctx, from, to)
	}))
	mux.HandleFunc("GET /api/manage/estimates", s.handlePeriodReport(func(ctx context.Context, from, to time.Time) (any, error) {
		return s.manage.Estimates(ctx, from, to)
	}))
	mux.HandleFunc("GET /api/manage/filament", s.handleFilament)
	mux.HandleFunc("GET /api/manage/calendar", s.handleCalendar)
	mux.HandleFunc("GET /api/manage/power", s.handlePowerMeter)
	mux.HandleFunc("POST /api/manage/power/readings", s.handlePowerAdd)
	mux.HandleFunc("DELETE /api/manage/power/readings/{id}", s.handlePowerDelete)
	mux.HandleFunc("GET /api/manage/cost/settings", s.handleCostSettingsGet)
	mux.HandleFunc("PUT /api/manage/cost/settings", s.handleCostSettings)
	mux.HandleFunc("GET /api/projects/{id}/summary", s.handleProductSummary)
	mux.HandleFunc("PUT /api/projects/{id}/parent", s.handleProjectParent)
}

// handleProductSummary sums up what was printed of a product and of the
// one-off orders made for it.
func (s *Server) handleProductSummary(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if _, err := s.store.GetProject(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	rep, err := s.manage.Summary(r.Context(), id)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// handleProjectParent links a one-off order to a catalog product
// ({"parent_id": 12}, 0 = no link).
func (s *Server) handleProjectParent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var req struct {
		ParentID int64 `json:"parent_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad JSON")
		return
	}
	ctx := r.Context()
	p, err := s.store.GetProject(ctx, id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if p.Kind != store.ProjectOneOff {
		writeError(w, http.StatusBadRequest, "only a one-off order is linked to a product")
		return
	}
	if req.ParentID != 0 {
		par, err := s.store.GetProject(ctx, req.ParentID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "no such product")
			return
		}
		if par.Kind == store.ProjectOneOff {
			writeError(w, http.StatusBadRequest, "the product must be a catalog product, not a one-off order")
			return
		}
	}
	if err := s.store.SetProjectParent(ctx, id, req.ParentID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("one-off order linked by hand", "order", p.Code, "parent", req.ParentID)
	p.ParentID = req.ParentID
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) manageReady(w http.ResponseWriter) bool {
	if s.manage == nil {
		writeError(w, http.StatusServiceUnavailable, "not available")
		return false
	}
	return true
}

func manageError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, manage.ErrInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrPurchaseNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) handlePurchases(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	list, err := s.manage.Purchases(r.Context())
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handlePurchaseSave adds an order (POST) or replaces one (PUT).
func (s *Server) handlePurchaseSave(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	var p store.Purchase
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "bad purchase: "+err.Error())
		return
	}
	p.ID = 0
	if r.Method == http.MethodPut {
		id, ok := pathID(r)
		if !ok {
			writeError(w, http.StatusBadRequest, "bad id")
			return
		}
		p.ID = id
	}
	if err := s.manage.SavePurchase(r.Context(), &p); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePurchaseDelete(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.manage.DeletePurchase(r.Context(), id); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStock(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	st, err := s.manage.Stock(r.Context())
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleStockCover matches {"needs": [{key, material, color, g}]} to the stock.
func (s *Server) handleStockCover(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	var req struct {
		Needs []manage.Need `json:"needs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Needs) > 1000 {
		writeError(w, http.StatusBadRequest, "need {needs: [{key, material, color, g}]}")
		return
	}
	c, err := s.manage.Cover(r.Context(), req.Needs)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// handleCountAdd records the filament of a material and colour on the shelf now.
func (s *Server) handleCountAdd(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	var c store.FilamentCount
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "need {material, color, grams}")
		return
	}
	if err := s.manage.AddCount(r.Context(), &c); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleCountDelete(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.manage.DeleteCount(r.Context(), id); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleWriteOff takes filament off the stock ({material, color, grams or all,
// reason, note}).
func (s *Server) handleWriteOff(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	var b struct {
		store.FilamentWriteOff
		All bool `json:"all"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		writeError(w, http.StatusBadRequest, "need {material, color, grams or all, reason}")
		return
	}
	if err := s.manage.WriteOff(r.Context(), &b.FilamentWriteOff, b.All); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b.FilamentWriteOff)
}

func (s *Server) handleWriteOffDelete(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.manage.DeleteWriteOff(r.Context(), id); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleReport is the work of one month (?month=YYYY-MM, default this one).
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	rep, err := s.manage.Report(r.Context(), r.URL.Query().Get("month"))
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// handleHours is the work of the printers hour by hour
// (?days=N, default 7; ?from=YYYY-MM-DD, default so that the period ends today).
func (s *Server) handleHours(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "days is a number")
			return
		}
		days = n
	}
	rep, err := s.manage.Hours(r.Context(), r.URL.Query().Get("from"), days)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// handleCost reports the cost of the prints that ended from ?from= to ?to=
// (YYYY-MM-DD, both days included; no from = all prints, no to = today).
// period reads ?from=YYYY-MM-DD&to=YYYY-MM-DD (both days included; left out:
// from the beginning, to now).
func period(r *http.Request) (time.Time, time.Time, error) {
	day := func(v string) (time.Time, error) {
		return time.ParseInLocation(time.DateOnly, v, time.Local)
	}
	from, to := time.Time{}, time.Now().Add(time.Minute)
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := day(v)
		if err != nil {
			return from, to, errors.New("from is YYYY-MM-DD")
		}
		from = t
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, err := day(v)
		if err != nil {
			return from, to, errors.New("to is YYYY-MM-DD")
		}
		to = t.AddDate(0, 0, 1)
	}
	return from, to, nil
}

// handlePeriodReport serves a report over ?from&to.
func (s *Server) handlePeriodReport(build func(ctx context.Context, from, to time.Time) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.manageReady(w) {
			return
		}
		from, to, err := period(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rep, err := build(r.Context(), from, to)
		if err != nil {
			manageError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	}
}

func (s *Server) handleCost(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	from, to, err := period(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := s.manage.Cost(r.Context(), from, to)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleCostSettings(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	// Only the fields sent change (Settings sends electricity, the cost
	// report its prices).
	req, err := s.manage.CostSettings(r.Context())
	if err != nil {
		manageError(w, err)
		return
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return
	}
	out, err := s.manage.SaveCostSettings(r.Context(), req)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleFilament reports the filament used in the last ?weeks= weeks (12)
// per material and colour and how long the stock lasts.
func (s *Server) handleFilament(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	weeks := 12
	if v := r.URL.Query().Get("weeks"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "weeks is a number")
			return
		}
		weeks = n
	}
	rep, err := s.manage.Filament(r.Context(), weeks)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// handleCalendar reports every day of ?year= (this year): prints, hours, filament.
func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	year := 0
	if v := r.URL.Query().Get("year"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "year is a number")
			return
		}
		year = n
	}
	rep, err := s.manage.Calendar(r.Context(), year)
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// handlePowerMeter reports the power of every printer and the meter readings.
func (s *Server) handlePowerMeter(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	rep, err := s.manage.Power(r.Context())
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// handlePowerAdd keeps a meter reading: {printer_id, kind: idle, watts} or
// {printer_id, kind: print, job_id, kwh}.
func (s *Server) handlePowerAdd(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	var in store.PowerReading
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad JSON")
		return
	}
	if err := s.manage.AddPowerReading(r.Context(), &in); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handlePowerDelete(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.manage.DeletePowerReading(r.Context(), id); err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCostSettingsGet returns the prices and printer power the cost report uses.
func (s *Server) handleCostSettingsGet(w http.ResponseWriter, r *http.Request) {
	if !s.manageReady(w) {
		return
	}
	set, err := s.manage.CostSettings(r.Context())
	if err != nil {
		manageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}
