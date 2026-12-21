package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func (s *Server) serviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/service/jobs", s.handleServiceJobs)
	mux.HandleFunc("GET /api/printers/{id}/service-jobs", s.handleServiceJobs)
	mux.HandleFunc("POST /api/printers/{id}/service-jobs", s.handleServiceJobAdd)
	mux.HandleFunc("PUT /api/service/jobs/{jid}", s.handleServiceJobUpdate)
	mux.HandleFunc("DELETE /api/service/jobs/{jid}", s.handleServiceJobDelete)
	mux.HandleFunc("POST /api/service/jobs/{jid}/done", s.handleServiceJobDone)
	mux.HandleFunc("DELETE /api/service/done/{did}", s.handleServiceDoneDelete)
	mux.HandleFunc("GET /api/service/orders", s.handleServiceOrders)
	mux.HandleFunc("POST /api/service/orders", s.handleServiceOrderAdd)
	mux.HandleFunc("PUT /api/service/orders/{oid}", s.handleServiceOrderSet)
	mux.HandleFunc("DELETE /api/service/orders/{oid}", s.handleServiceOrderDelete)
	mux.HandleFunc("POST /api/service/orders/{oid}/finish", s.handleServiceOrderFinish)
	mux.HandleFunc("POST /api/service/items/{iid}/done", s.handleServiceItemTick)
	mux.HandleFunc("DELETE /api/service/items/{iid}/done", s.handleServiceItemTick)
}

// serviceJobInput is what a person says about a service job.
type serviceJobInput struct {
	Name      string  `json:"name"`
	Note      string  `json:"note"`
	EveryH    float64 `json:"every_h"`
	EveryKg   float64 `json:"every_kg"`
	EveryDays float64 `json:"every_days"`
	// Since: when it was last done (empty = now; only for a new job).
	Since string `json:"since"`
}

func (in *serviceJobInput) check() error {
	in.Name, in.Note = strings.Join(strings.Fields(in.Name), " "), strings.TrimSpace(in.Note)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		return errors.New("name the job (up to 80 letters)")
	case len(in.Note) > 500:
		return errors.New("note too long")
	case in.EveryH < 0 || in.EveryKg < 0 || in.EveryDays < 0 || in.EveryH > 1e6 || in.EveryKg > 1e5 || in.EveryDays > 1e4:
		return errors.New("intervals must be 0 (none) or positive")
	}
	return nil
}

func servicePathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// pastTime reads an RFC 3339 time not in the future (empty = now).
func pastTime(v string) (time.Time, error) {
	now := time.Now()
	if v == "" {
		return now, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil || t.After(now.Add(time.Minute)) {
		return now, errors.New("the time must be a past time (RFC 3339)")
	}
	return t, nil
}

func serviceResult(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrOrderClosed):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleServiceJobs lists the service jobs of a printer (or of all) with the
// work since each was last done.
func (s *Server) handleServiceJobs(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ServiceJobs(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleServiceJobAdd records a new service job of a printer.
func (s *Server) handleServiceJobAdd(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.hub.Get(id); !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var in serviceJobInput
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	since, err := pastTime(in.Since)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	j := &store.ServiceJob{PrinterID: id, Name: in.Name, Note: in.Note, EveryH: in.EveryH, EveryKg: in.EveryKg,
		EveryDays: in.EveryDays, Since: since}
	if err := s.store.AddServiceJob(r.Context(), j); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("service job added", "printer", id, "name", j.Name)
	writeJSON(w, http.StatusOK, j)
}

// handleServiceJobUpdate changes the name, note and intervals of a job.
func (s *Server) handleServiceJobUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "jid")
	var in serviceJobInput
	if !ok || json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {name, note, every_h, every_kg, every_days}")
		return
	}
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	serviceResult(w, s.store.UpdateServiceJob(r.Context(), store.ServiceJob{ID: id, Name: in.Name, Note: in.Note,
		EveryH: in.EveryH, EveryKg: in.EveryKg, EveryDays: in.EveryDays}))
}

// handleServiceJobDelete forgets a job and its records.
func (s *Server) handleServiceJobDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "jid")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	serviceResult(w, s.store.DeleteServiceJob(r.Context(), id))
}

// handleServiceJobDone records a job done (now or at a past time), outside
// of a service order.
func (s *Server) handleServiceJobDone(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "jid")
	var in struct {
		At   string `json:"at"`
		Note string `json:"note"`
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if r.ContentLength != 0 && json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {at, note}")
		return
	}
	at, err := pastTime(in.At)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Note = strings.TrimSpace(in.Note); len(in.Note) > 500 {
		writeError(w, http.StatusBadRequest, "note too long")
		return
	}
	d := &store.ServiceDone{JobID: id, DoneAt: at, Note: in.Note}
	if err := s.store.MarkServiceDone(r.Context(), d); err != nil {
		serviceResult(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// handleServiceDoneDelete forgets a record of a job done.
func (s *Server) handleServiceDoneDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "did")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	serviceResult(w, s.store.DeleteServiceDone(r.Context(), id))
}

// handleServiceOrders lists the open service orders and the ones finished
// in the last 30 days (?days=N for more).
func (s *Server) handleServiceOrders(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v > 0 && v <= 3650 {
		days = v
	}
	list, err := s.store.ServiceOrders(r.Context(), time.Now().AddDate(0, 0, -days))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": list, "today": store.Today()})
}

// serviceOrderInput plans services: one order per printer, each for its day.
type serviceOrderInput struct {
	Orders []struct {
		PrinterID string  `json:"printer_id"`
		Day       string  `json:"day"`
		Note      string  `json:"note"`
		Jobs      []int64 `json:"jobs"`
		Parts     []int64 `json:"parts"`
	} `json:"orders"`
}

func checkDay(day string) error {
	if _, err := time.ParseInLocation("2006-01-02", day, time.Local); err != nil {
		return errors.New("day must be YYYY-MM-DD")
	}
	return nil
}

// handleServiceOrderAdd plans services for the operator.
func (s *Server) handleServiceOrderAdd(w http.ResponseWriter, r *http.Request) {
	var in serviceOrderInput
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || len(in.Orders) == 0 || len(in.Orders) > 100 {
		writeError(w, http.StatusBadRequest, "need {orders: [{printer_id, day, note, jobs, parts}]}")
		return
	}
	ctx := r.Context()
	jobs, err := s.store.ServiceJobs(ctx, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	parts, err := s.store.Consumables(ctx, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	jobByID := map[int64]store.ServiceJob{}
	for _, j := range jobs {
		jobByID[j.ID] = j
	}
	partByID := map[int64]store.Consumable{}
	for _, c := range parts {
		if c.RemovedAt.IsZero() {
			partByID[c.ID] = c
		}
	}
	var orders []store.ServiceOrder
	for _, o := range in.Orders {
		st, ok := s.hub.Get(o.PrinterID)
		if !ok {
			writeError(w, http.StatusNotFound, "printer not found: "+o.PrinterID)
			return
		}
		if err := checkDay(o.Day); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if o.Note = strings.TrimSpace(o.Note); len(o.Note) > 500 {
			writeError(w, http.StatusBadRequest, "note too long")
			return
		}
		so := store.ServiceOrder{PrinterID: o.PrinterID, Day: o.Day, Note: o.Note}
		for _, id := range o.Jobs {
			j, ok := jobByID[id]
			if !ok || j.PrinterID != o.PrinterID {
				writeError(w, http.StatusBadRequest, "no such service job of that printer: "+strconv.FormatInt(id, 10))
				return
			}
			so.Items = append(so.Items, store.ServiceItem{Kind: store.ServiceItemJob, RefID: id, Name: j.Name})
		}
		for _, id := range o.Parts {
			c, ok := partByID[id]
			if !ok || c.PrinterID != o.PrinterID {
				writeError(w, http.StatusBadRequest, "no such part on that printer: "+strconv.FormatInt(id, 10))
				return
			}
			name := "Replace " + c.Name
			if c.OnSlot {
				name += " of slot " + printer.SlotName(st, printer.Tray{Unit: c.Unit, Slot: c.Slot})
			}
			so.Items = append(so.Items, store.ServiceItem{Kind: store.ServiceItemPart, RefID: id, Name: name})
		}
		if len(so.Items) == 0 || len(so.Items) > 100 {
			writeError(w, http.StatusBadRequest, store.ErrNoItems.Error())
			return
		}
		orders = append(orders, so)
	}
	for i := range orders {
		if err := s.store.AddServiceOrder(ctx, &orders[i]); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.log.Info("service planned", "printer", orders[i].PrinterID, "day", orders[i].Day, "items", len(orders[i].Items))
	}
	writeJSON(w, http.StatusOK, orders)
}

// handleServiceOrderSet moves an open service to another day.
func (s *Server) handleServiceOrderSet(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "oid")
	var in struct {
		Day  string `json:"day"`
		Note string `json:"note"`
	}
	if !ok || json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {day, note}")
		return
	}
	if err := checkDay(in.Day); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Note = strings.TrimSpace(in.Note); len(in.Note) > 500 {
		writeError(w, http.StatusBadRequest, "note too long")
		return
	}
	serviceResult(w, s.store.SetServiceOrder(r.Context(), id, in.Day, in.Note))
}

// handleServiceOrderDelete cancels an open service.
func (s *Server) handleServiceOrderDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "oid")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	serviceResult(w, s.store.DeleteServiceOrder(r.Context(), id))
}

// handleServiceOrderFinish closes a service: the ticked jobs are recorded
// done, the ticked parts replaced; the printer may print again.
func (s *Server) handleServiceOrderFinish(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "oid")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	err := s.store.FinishServiceOrder(r.Context(), id, time.Now())
	if err == nil {
		s.log.Info("service finished", "order", id)
	}
	serviceResult(w, err)
}

// handleServiceItemTick marks one thing of an open service done (POST) or
// not done (DELETE).
func (s *Server) handleServiceItemTick(w http.ResponseWriter, r *http.Request) {
	id, ok := servicePathID(r, "iid")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var at time.Time
	if r.Method == http.MethodPost {
		at = time.Now()
	}
	serviceResult(w, s.store.TickServiceItem(r.Context(), id, at))
}
