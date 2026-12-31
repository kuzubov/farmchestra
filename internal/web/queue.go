package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kuzubov/farmchestra/internal/launch"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/queue"
	"github.com/kuzubov/farmchestra/internal/store"
)

// UseQueue enables the print queue endpoints.
func (s *Server) UseQueue(q *queue.Queue) { s.queue = q }

func (s *Server) queueRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/queue", s.handleQueue)
	mux.HandleFunc("POST /api/queue/tasks", s.handleTaskCreate)
	mux.HandleFunc("PUT /api/queue/tasks/{id}", s.handleTaskUpdate)
	mux.HandleFunc("DELETE /api/queue/tasks/{id}", s.handleTaskDelete)
	mux.HandleFunc("PUT /api/queue/tasks/{id}/plates/{plate}", s.handleTaskPlate)
	mux.HandleFunc("PUT /api/queue/tasks/{id}/kinds/{kind}", s.handleTaskKind)
	mux.HandleFunc("GET /api/queue/tasks/{id}/plate_edits", s.handleTaskPlateEdits)
	mux.HandleFunc("GET /api/queue/tasks/{id}/plates/{plate}/prints", s.handlePlatePrints)
	mux.HandleFunc("GET /api/queue/tasks/{id}/labels", s.handleTaskLabels)
	mux.HandleFunc("GET /api/jobs/{id}/parts", s.handleJobParts)
	mux.HandleFunc("DELETE /api/bad-parts/{id}", s.handleUnmarkParts)
	mux.HandleFunc("GET /api/queue/per-plate", s.handlePerPlate)
	mux.HandleFunc("PUT /api/queue/order", s.handleQueueOrder)
	mux.HandleFunc("POST /api/queue/tasks/{id}/issues-seen", s.handleTaskIssuesSeen)
	mux.HandleFunc("POST /api/queue/start", s.handleQueueStart)
	mux.HandleFunc("POST /api/queue/prepare", s.handleQueuePrepare)
	mux.HandleFunc("GET /api/queue/prepared/{id}/picture", s.handlePreparedPicture)
	mux.HandleFunc("POST /api/queue/prepared/{id}/start", s.handlePreparedStart)
	mux.HandleFunc("POST /api/queue/prepared/{id}/cancel", s.handlePreparedCancel)
	mux.HandleFunc("GET /api/queue/night", s.handleNightGet)
	mux.HandleFunc("PUT /api/queue/night", s.handleNightSet)
	mux.HandleFunc("GET /api/queue/hours", s.handleHoursGet)
	mux.HandleFunc("PUT /api/queue/hours", s.handleHoursSet)
	s.seriesRoutes(mux)
}

// handleHoursGet gives the hours with a person at the printers and the quiet
// hours: {work: {days: [[{from, to}], ...]} or null, quiet: {from, to}}.
func (s *Server) handleHoursGet(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.queue.Hours(r.Context()))
}

// handleHoursSet saves them.
func (s *Server) handleHoursSet(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var in queue.FarmHours
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {work: {days: [7 lists of {from, to}]} or null, quiet: {from, to}}")
		return
	}
	if err := s.queue.SetHours(r.Context(), in); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.queue.Hours(r.Context()))
}

// handleNightGet gives the night window ({from, to}, "HH:MM" local time).
func (s *Server) handleNightGet(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.queue.Night(r.Context()))
}

// handleNightSet saves the night window: tasks marked "night" start their
// long plates in it.
func (s *Server) handleNightSet(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var in queue.NightWindow
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {from, to}")
		return
	}
	if err := s.queue.SetNight(r.Context(), in); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) queueReady(w http.ResponseWriter) bool {
	if s.queue == nil {
		writeError(w, http.StatusNotFound, "the queue is not available")
		return false
	}
	return true
}

// queueError answers a failed queue action.
func queueError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrTaskNotFound), errors.Is(err, store.ErrSeriesNotFound), errors.Is(err, store.ErrProjectNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, queue.ErrInput), errors.Is(err, queue.ErrNoFiles), errors.Is(err, queue.ErrNoPlate),
		errors.Is(err, store.ErrTaskPlateGone), errors.Is(err, store.ErrNoKind):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, queue.ErrNothing), errors.Is(err, queue.ErrNotActive), errors.Is(err, queue.ErrPrinting),
		errors.Is(err, queue.ErrPrinterTaken), errors.Is(err, queue.ErrCannotSwitch), errors.Is(err, queue.ErrQuiet),
		errors.Is(err, projects.ErrCombine), errors.Is(err, projects.ErrNotSliced):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, queue.ErrNotAllowed):
		writeError(w, http.StatusForbidden, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// handleQueue lists the tasks and the next plate for every free printer.
func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	o, err := s.queue.Overview(r.Context())
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

// handleTaskCreate adds {project_id, variant, sets, colors, name, notes}.
func (s *Server) handleTaskCreate(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var in queue.TaskInput
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ProjectID == 0 {
		writeError(w, http.StatusBadRequest, "need {project_id, variant, sets}")
		return
	}
	t, err := s.queue.Create(r.Context(), in)
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func taskID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad task id")
		return 0, false
	}
	return id, true
}

// handleTaskUpdate saves {name, notes, colors, status}.
func (s *Server) handleTaskUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	var in queue.TaskInput
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {name, notes, colors, status}")
		return
	}
	if err := s.queue.Update(r.Context(), id, in); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleTaskDelete removes a task with nothing printing.
func (s *Server) handleTaskDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	if err := s.queue.Delete(r.Context(), id); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleTaskPlate sets {copies, done, reason?} of one plate by hand.
func (s *Server) handleTaskPlate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	plate, err := strconv.Atoi(r.PathValue("plate"))
	var in struct {
		Copies int    `json:"copies"`
		Done   int    `json:"done"`
		Reason string `json:"reason"`
	}
	if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "need {copies, done}")
		return
	}
	p := store.TaskPlate{Plate: plate, Copies: in.Copies, Done: in.Done}
	if err := s.queue.SetPlate(r.Context(), id, p, in.Reason); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleTaskKind sets {pieces} asked for of one kind (from 1) of a mixed task.
func (s *Server) handleTaskKind(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	kind, err := strconv.Atoi(r.PathValue("kind"))
	var in struct {
		Pieces *int `json:"pieces"`
	}
	if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil || in.Pieces == nil {
		writeError(w, http.StatusBadRequest, "need {pieces}")
		return
	}
	if err := s.queue.SetKind(r.Context(), id, kind, *in.Pieces); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleTaskPlateEdits lists the changes made by hand to the plates of a task.
func (s *Server) handleTaskPlateEdits(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	edits, err := s.queue.PlateEdits(r.Context(), id)
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, edits)
}

// handlePlatePrints lists the finished prints of a task plate (to find which
// one a bad copy came from).
func (s *Server) handlePlatePrints(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	plate, err := strconv.Atoi(r.PathValue("plate"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad plate")
		return
	}
	list, err := s.store.PlatePrints(r.Context(), id, plate)
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleTaskLabels lists the names of the things on every plate of a task:
// {plate: [name, ...]}, to find the plate of one.
func (s *Server) handleTaskLabels(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	l, err := s.queue.TaskLabels(r.Context(), id)
	if err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// handleJobParts lists the things on the plate of a print, with their shapes.
func (s *Server) handleJobParts(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	p, err := s.queue.JobParts(r.Context(), id)
	if err != nil {
		partsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// handleUnmarkParts takes back a bad mark of some things of a print.
func (s *Server) handleUnmarkParts(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	if err := s.queue.UnmarkParts(r.Context(), id); err != nil {
		partsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// partsError answers a failed action on the things of a print.
func partsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "print not found")
	case errors.Is(err, store.ErrPartsBad), errors.Is(err, store.ErrJobRejected), errors.Is(err, store.ErrNotRejected):
		writeError(w, http.StatusConflict, err.Error())
	default:
		queueError(w, err)
	}
}

// handlePerPlate gives the pieces per plate the newest serial task of a
// variant used (?project=&variant=): plate -> printer model -> pieces.
func (s *Server) handlePerPlate(w http.ResponseWriter, r *http.Request) {
	project, err := strconv.ParseInt(r.URL.Query().Get("project"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "need project")
		return
	}
	per, err := s.store.LastPerPlate(r.Context(), project, r.URL.Query().Get("variant"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, per)
}

// handleTaskIssuesSeen marks the failed prints of a task so far as seen.
func (s *Server) handleTaskIssuesSeen(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok || !s.queueReady(w) {
		return
	}
	if err := s.queue.SeenIssues(r.Context(), id); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleQueueOrder puts the tasks in the order {ids}.
func (s *Server) handleQueueOrder(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {ids}")
		return
	}
	if err := s.queue.Order(r.Context(), req.IDs); err != nil {
		queueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleQueueStart prints a plate of a task on a printer:
// {printer_id, task_id, plate, timelapse, slots}. Refusals come with the check result.
func (s *Server) handleQueueStart(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var req struct {
		PrinterID string `json:"printer_id"`
		TaskID    int64  `json:"task_id"`
		Plate     int    `json:"plate"`
		Copies    int    `json:"copies"` // at most this many copies laid out by the farm (0 = full or what is missing)
		More      bool   `json:"more"`   // copies may be over what is missing
		Timelapse bool   `json:"timelapse"`
		// Slots chosen for the filaments of the file (colour rule "manual").
		Slots map[int]printer.TrayRef `json:"slots"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.PrinterID == "" || req.TaskID == 0 || req.Plate < 1 {
		writeError(w, http.StatusBadRequest, "need {printer_id, task_id, plate}")
		return
	}
	// The slicing and upload go on even if the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
	defer cancel()
	res, err := s.queue.Start(ctx, req.PrinterID, req.TaskID, req.Plate, req.Copies, req.More, req.Timelapse, req.Slots)
	writeStartResult(w, res, err)
}

// writeStartResult answers the outcome of sending a print.
func writeStartResult(w http.ResponseWriter, res launch.Result, err error) {
	var rej *printer.RejectedError
	switch {
	case errors.Is(err, launch.ErrNotPrintable), errors.Is(err, launch.ErrHeld):
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error(), "result": res})
	case errors.As(err, &rej):
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error(), "result": res})
	case errors.Is(err, printer.ErrNoAck):
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "confirmed": false, "result": res,
			"message": "sent, but the printer did not confirm: watch it"})
	case errors.Is(err, launch.ErrNoPrepared):
		writeJSON(w, http.StatusGone, map[string]any{"ok": false, "error": err.Error(), "result": res})
	case err != nil && res.PrinterID == "":
		queueError(w, err)
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error(), "result": res})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "confirmed": true, "result": res})
	}
}

// handleQueuePrepare slices a plate of a task for a printer and draws it; the
// print waits for the confirmation (prepared/{id}/start) or not (cancel).
func (s *Server) handleQueuePrepare(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	var req struct {
		PrinterID string                  `json:"printer_id"`
		TaskID    int64                   `json:"task_id"`
		Plate     int                     `json:"plate"`
		Copies    int                     `json:"copies"`
		More      bool                    `json:"more"`
		Timelapse bool                    `json:"timelapse"`
		Slots     map[int]printer.TrayRef `json:"slots"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.PrinterID == "" || req.TaskID == 0 || req.Plate < 1 {
		writeError(w, http.StatusBadRequest, "need {printer_id, task_id, plate}")
		return
	}
	// The slicing goes on even if the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
	defer cancel()
	pr, res, err := s.queue.Prepare(ctx, req.PrinterID, req.TaskID, req.Plate, req.Copies, req.More, req.Timelapse, req.Slots)
	if err != nil {
		writeStartResult(w, res, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": pr.ID, "result": pr.Result, "expires": pr.Expires,
		"picture": len(pr.Picture) > 0})
}

// handlePreparedPicture answers the picture of a prepared print (PNG).
func (s *Server) handlePreparedPicture(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	pic := s.queue.Picture(r.PathValue("id"))
	if pic == nil {
		writeError(w, http.StatusNotFound, "no picture")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pic)
}

// handlePreparedStart sends a prepared print and starts it.
func (s *Server) handlePreparedStart(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	// The upload goes on even if the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Minute)
	defer cancel()
	res, err := s.queue.Confirm(ctx, r.PathValue("id"))
	writeStartResult(w, res, err)
}

// handlePreparedCancel drops a prepared print.
func (s *Server) handlePreparedCancel(w http.ResponseWriter, r *http.Request) {
	if !s.queueReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": s.queue.Cancel(r.PathValue("id"))})
}
