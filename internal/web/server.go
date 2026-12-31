// Package web serves the HTTP API, the WebSocket live feed and the embedded web UIs:
// the operator app (built from web/ into dist/app) at / and the wall monitor at /monitor/.
package web

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/kuzubov/farmchestra/internal/backup"
	"github.com/kuzubov/farmchestra/internal/camera"
	"github.com/kuzubov/farmchestra/internal/chips"
	"github.com/kuzubov/farmchestra/internal/datadir"
	"github.com/kuzubov/farmchestra/internal/fleet"
	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/hms"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/intake"
	"github.com/kuzubov/farmchestra/internal/jobs"
	"github.com/kuzubov/farmchestra/internal/manage"
	"github.com/kuzubov/farmchestra/internal/operator"
	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/printer/bambu"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/queue"
	"github.com/kuzubov/farmchestra/internal/recording"
	"github.com/kuzubov/farmchestra/internal/spools"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

//go:embed static
var staticFS embed.FS

// dist/app is produced by the frontend build (web/, npm run build). The directory
// may hold only a placeholder when the UI was not built; the server still works.
//
//go:embed all:dist
var distFS embed.FS

// Server is the HTTP front end.
type Server struct {
	log *slog.Logger
	// stop shuts the server down (POST /api/server/stop); version is reported
	// by GET /api/server/health.
	stop    func()
	version string
	hub     *hub.Hub
	store   *store.Store
	// discovered lists printers seen on the network (configured or not).
	discovered func() any
	fleet      *fleet.Fleet
	storage    *storage.Manager
	mediaDir   string
	recording  *recording.Manager
	data       *datadir.Control
	projects   *projects.Manager
	bed        BedKeeper
	backup     *backup.Manager
	power      *power.Manager
	queue      *queue.Queue
	camera     *camera.Manager
	plates     *plates.Manager
	chips      *chips.Manager
	spools     *spools.Service
	catalog    *hms.Catalog
	intake     *intake.Service
	presets    *presets.Store
	manage     *manage.Manager
	// filaments are Bambu Studio's system filaments by filament id.
	filaments map[string]presets.SystemFilament
	operator  *operator.Service
}

// New creates the server.
func New(log *slog.Logger, h *hub.Hub, st *store.Store, discovered func() any, fl *fleet.Fleet, sm *storage.Manager, mediaDir string, rec *recording.Manager, data *datadir.Control) *Server {
	return &Server{log: log, hub: h, store: st, discovered: discovered, fleet: fl, storage: sm, mediaDir: mediaDir, recording: rec, data: data}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/printers", s.handlePrinters)
	mux.HandleFunc("POST /api/printers", s.handleAddPrinter)
	mux.HandleFunc("DELETE /api/printers/{id}", s.handleRemovePrinter)
	mux.HandleFunc("POST /api/discovery/scan", s.handleScanNetwork)
	mux.HandleFunc("POST /api/discovery/code", s.handleTryCode)
	mux.HandleFunc("GET /api/printers/{id}", s.handlePrinter)
	mux.HandleFunc("PATCH /api/printers/{id}", s.handleUpdatePrinter)
	mux.HandleFunc("POST /api/printers/{id}/command", s.handleCommand)
	mux.HandleFunc("POST /api/printers/{id}/slots", s.handleSetSlot)
	mux.HandleFunc("DELETE /api/printers/{id}/slots/pending", s.handleDropPendingSlot)
	s.chipRoutes(mux)
	s.spoolRoutes(mux)
	mux.HandleFunc("GET /api/filaments", s.handleFilaments)
	mux.HandleFunc("GET /api/printers/{id}/files", s.handleListFiles)
	mux.HandleFunc("POST /api/printers/{id}/files/delete", s.handleDeleteFiles)
	mux.HandleFunc("POST /api/printers/{id}/storage/scan", s.handleScan)
	mux.HandleFunc("POST /api/printers/{id}/bed-clear", s.handleBedClear)
	mux.HandleFunc("POST /api/printers/{id}/errors/{code}/checked", s.handleErrorChecked)
	mux.HandleFunc("POST /api/printers/{id}/files/archive", s.handleArchive)
	mux.HandleFunc("GET /api/jobs", s.handleJobs)
	mux.HandleFunc("GET /api/usage", s.handleUsage)
	mux.HandleFunc("GET /api/usage/jobs", s.handleUsageJobs)
	mux.HandleFunc("PUT /api/jobs/{id}/stop-reason", s.handleStopReason)
	mux.HandleFunc("POST /api/jobs/{id}/bad", s.handleJobBad)
	mux.HandleFunc("DELETE /api/jobs/{id}/bad", s.handleJobBad)
	mux.HandleFunc("PUT /api/jobs/{id}/good", s.handleJobGood)
	mux.HandleFunc("PUT /api/printers/{id}/recording", s.handleRecording)
	mux.HandleFunc("GET /api/media", s.handleMediaList)
	mux.HandleFunc("GET /media/{id}", s.handleMediaFile)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/layouts/{page}", s.handleLayout)
	mux.HandleFunc("PUT /api/layouts/{page}", s.handleSaveLayout)
	mux.HandleFunc("GET /api/hms/catalog", s.handleCatalog)
	mux.HandleFunc("POST /api/hms/catalog", s.handleImportCatalog)
	mux.HandleFunc("POST /api/hms/catalog/download", s.handleDownloadCatalog)
	mux.HandleFunc("GET /api/hms/rules", s.handleRules)
	mux.HandleFunc("PUT /api/hms/rules/{code}", s.handleSetRule)
	mux.HandleFunc("DELETE /api/hms/rules/{code}", s.handleDeleteRule)
	mux.HandleFunc("GET /api/discovered", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.discovered()) })
	s.projectRoutes(mux)
	s.backupRoutes(mux)
	s.controlRoutes(mux)
	s.powerRoutes(mux)
	s.queueRoutes(mux)
	s.intakeRoutes(mux)
	s.presetRoutes(mux)
	s.cameraRoutes(mux)
	s.screenPictureRoutes(mux)
	s.plateRoutes(mux)
	s.nozzleRoutes(mux)
	s.consumableRoutes(mux)
	s.serviceRoutes(mux)
	s.manageRoutes(mux)
	s.operatorRoutes(mux)
	mux.HandleFunc("GET /api/groups", s.handleGroups)
	mux.HandleFunc("POST /api/groups", s.handleSaveGroup)
	mux.HandleFunc("PUT /api/groups/{id}", s.handleSaveGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.handleDeleteGroup)
	mux.HandleFunc("GET /api/server/storage", s.handleDataStatus)
	mux.HandleFunc("POST /api/server/storage/check", s.handleDataCheck)
	mux.HandleFunc("POST /api/server/storage/move", s.handleDataMove)
	mux.HandleFunc("GET /api/server/folders", s.handleFolders)
	mux.HandleFunc("GET /ws", s.handleWS)

	monitor, _ := fs.Sub(staticFS, "static")
	monitorFiles := http.StripPrefix("/monitor/", http.FileServer(http.FS(monitor)))
	mux.Handle("GET /monitor/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache") // always check for a new version
		monitorFiles.ServeHTTP(w, r)
	}))
	mux.Handle("GET /", s.appHandler())
	return tracked(mux)
}

// tracked registers every request that changes something as work under way:
// a soft stop of the farm waits for it (uploads, sends, saves).
func tracked(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions ||
			strings.HasPrefix(r.URL.Path, "/api/server/power") || r.URL.Path == "/api/server/stop" {
			next.ServeHTTP(w, r)
			return
		}
		done := power.Begin("request " + r.Method + " " + r.URL.Path)
		defer done()
		next.ServeHTTP(w, r)
	})
}

// appHandler serves the operator single-page app, or a hint when it was not built.
func (s *Server) appHandler() http.Handler {
	app, err := fs.Sub(distFS, "dist/app")
	if err == nil {
		if _, err = fs.Stat(app, "index.html"); err == nil {
			files := http.FileServer(http.FS(app))
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/", "/index.html", "/themes.css", "/theme.js", "/region.js", "/zones.js", "/lang/de.js", "/lang/fr.js", "/lang/it.js", "/lang/es.js", "/scenes.js": // names without a hash: always check for a new version
					w.Header().Set("Cache-Control", "no-cache")
				}
				files.ServeHTTP(w, r)
			})
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Farmchestra</title>
<p>The operator UI is not built into this binary. Build it with <code>build.ps1</code>
(or <code>npm run build</code> in <code>web/</code>) and rebuild the server.</p>
<p><a href="/monitor/">Open the wall monitor</a></p>`))
	})
}

func (s *Server) handlePrinters(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.hub.Snapshot())
}

func (s *Server) handlePrinter(w http.ResponseWriter, r *http.Request) {
	st, ok := s.hub.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleUpdatePrinter changes the label and/or the display name.
func (s *Server) handleUpdatePrinter(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, ok := s.hub.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var req struct {
		Label *string `json:"label"`
		Name  *string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	label, name := cur.Label, cur.Name
	if req.Label != nil {
		label = strings.TrimSpace(*req.Label)
	}
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if label == "" {
		writeError(w, http.StatusBadRequest, "label must not be empty")
		return
	}
	if len(label) > 32 || len(name) > 64 {
		writeError(w, http.StatusBadRequest, "label (max 32) or name (max 64) too long")
		return
	}
	switch err := s.store.SetPrinterMeta(r.Context(), id, label, name); {
	case errors.Is(err, store.ErrLabelTaken):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "printer not found")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.SetMeta(id, label, name)
	st, _ := s.hub.Get(id)
	writeJSON(w, http.StatusOK, st)
}

// handleCommand sends a control command and reports how the printer reacted.
func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, ok := s.fleet.Driver(id)
	if !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var req struct {
		Action printer.Action `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Action.Valid() {
		writeError(w, http.StatusBadRequest, "unknown action")
		return
	}
	var err error
	if req.Action == printer.ActionIdentify {
		var how string
		how, err = s.fleet.Identify(r.Context(), id)
		s.log.Info("command", "printer", id, "action", req.Action, "how", how, "err", err)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "confirmed": true, "message": how})
			return
		}
	} else {
		c, ok := d.(printer.Commander)
		if !ok {
			writeError(w, http.StatusNotImplemented, printer.ErrUnsupported.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		err = c.Command(ctx, req.Action)
		s.log.Info("command", "printer", id, "action", req.Action, "err", err)
	}

	var rej *printer.RejectedError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "confirmed": true})
	case errors.Is(err, printer.ErrNoAck):
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "confirmed": false, "message": err.Error()})
	case errors.Is(err, printer.ErrUnsupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	case errors.Is(err, printer.ErrOffline):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.As(err, &rej):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

// handleAddPrinter adds a printer entered by hand after checking that it answers.
func (s *Server) handleAddPrinter(w http.ResponseWriter, r *http.Request) {
	var req fleet.AddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(req.Label) > 32 || len(req.Name) > 64 {
		writeError(w, http.StatusBadRequest, "label (max 32) or name (max 64) too long")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	cfg, err := s.fleet.AddManual(ctx, req)
	switch {
	case errors.Is(err, bambu.ErrBadCode):
		writeError(w, http.StatusUnprocessableEntity, "the printer refused the access code")
		return
	case errors.Is(err, store.ErrLabelTaken):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	st, _ := s.hub.Get(cfg.ID)
	writeJSON(w, http.StatusCreated, st)
}

// handleRemovePrinter removes a printer from the farm (nothing is changed on the printer).
func (s *Server) handleRemovePrinter(w http.ResponseWriter, r *http.Request) {
	switch err := s.fleet.Remove(r.Context(), r.PathValue("id")); {
	case errors.Is(err, fleet.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleScanNetwork looks for printers on the local network.
func (s *Server) handleScanNetwork(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.fleet.Scan(ctx))
}

// handleTryCode tries a Bambu access code on the chosen printer, then on every
// other new Bambu printer, and adds the ones that accept it.
func (s *Server) handleTryCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
		Host string `json:"host"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	attempts, err := s.fleet.TryCode(ctx, req.Code, req.Host)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attempts": attempts})
}

// storageError maps storage errors to HTTP codes.
func storageError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrNotSupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	case errors.Is(err, printer.ErrOffline):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, storage.ErrBusy):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hub.Get(r.PathValue("id")); !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = "/"
	}
	files, err := s.storage.List(r.Context(), r.PathValue("id"), dir)
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dir": dir, "files": files})
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hub.Get(r.PathValue("id")); !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	u, err := s.storage.Scan(r.Context(), r.PathValue("id"))
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// handleDeleteFiles: {"paths": ["/ipcam/a.mp4", ...]}
func (s *Server) handleDeleteFiles(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.hub.Get(id); !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Paths) == 0 || len(req.Paths) > 5000 {
		writeError(w, http.StatusBadRequest, "need 1..5000 paths")
		return
	}
	n, rejected, err := s.storage.Delete(r.Context(), id, req.Paths)
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n, "rejected": rejected})
}

// handleArchive downloads files to the server, then deletes them from the printer
// (in the background): {"paths": [...]}.
func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.hub.Get(id); !ok {
		writeError(w, http.StatusNotFound, "printer not found")
		return
	}
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Paths) == 0 || len(req.Paths) > 5000 {
		writeError(w, http.StatusBadRequest, "need 1..5000 paths")
		return
	}
	dest := filepath.Join(s.mediaDir, storage.SafeName(id), "archive_"+time.Now().Format("2006-01-02_1504"))
	err := s.storage.StartArchive(id, req.Paths, dest, fmt.Sprintf("download and delete %d file(s)", len(req.Paths)),
		func(a storage.Archived) {
			if a.Local == "" {
				return
			}
			m := &store.Media{PrinterID: id, Kind: a.Kind, Name: filepath.Base(a.Local), Source: a.Source,
				Path: a.Local, Size: a.Size, CreatedAt: time.Now()}
			if err := s.store.AddMedia(context.Background(), m); err != nil {
				s.log.Error("media record", "err", err)
			}
		})
	if err != nil {
		storageError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "dest": dest})
}

// handleRecording sets the camera recording policy: {"mode": "off" | "once" | "always"}.
func (s *Server) handleRecording(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	switch err := s.recording.SetMode(r.Context(), r.PathValue("id"), req.Mode); {
	case errors.Is(err, recording.ErrUnsupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		st, _ := s.hub.Get(r.PathValue("id"))
		writeJSON(w, http.StatusOK, st)
	}
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	jobs, err := s.store.ListJobsPage(r.Context(), q.Get("printer"), limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The number of all jobs, for pages.
	if n, err := s.store.CountJobs(r.Context(), q.Get("printer")); err == nil {
		w.Header().Set("X-Total-Count", strconv.Itoa(n))
	}
	writeJSON(w, http.StatusOK, jobs)
}

// handleUsage sums up the work of every printer: prints, hours, filament
// through the head and through every slot.
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.PrinterUsages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleUsageJobs lists prints with the slicer's estimate and the outcome:
// ?printer=<id>&limit=N.
func (s *Server) handleUsageJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.store.JobUsages(r.Context(), r.URL.Query().Get("printer"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []store.JobUsage{}
	}
	writeJSON(w, http.StatusOK, list)
}

// handleMediaList: ?printer=<id>&unlinked=1 (media not linked to a job).
func (s *Server) handleMediaList(w http.ResponseWriter, r *http.Request) {
	var job int64
	if r.URL.Query().Get("unlinked") != "" {
		job = -1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.store.ListMedia(r.Context(), r.URL.Query().Get("printer"), job, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleMediaFile serves a collected file (supports ranges for video players).
// ?download=1 asks the browser to save it.
func (s *Server) handleMediaFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	m, err := s.store.GetMedia(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(m.Path)
	if err != nil {
		writeError(w, http.StatusGone, "file is no longer on the server")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	disp := "inline"
	if r.URL.Query().Get("download") != "" {
		disp = "attachment"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, m.Name))
	http.ServeContent(w, r, m.Name, fi.ModTime(), f)
}

var codeRe = regexp.MustCompile(`^[0-9A-F]{4}(_[0-9A-F]{4}){1,3}$`)

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.HMSRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleSetRule sets the farm-wide level of an error code: {"level": "ignore", "note": "..."}.
func (s *Server) handleSetRule(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	var req struct {
		Level hms.Level `json:"level"`
		Note  string    `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Level.Valid() || !codeRe.MatchString(code) {
		writeError(w, http.StatusBadRequest, "need a code like 0500_0300_0002_000E and level critical, warning, info or ignore")
		return
	}
	rule := store.HMSRule{Code: code, Level: string(req.Level), Note: strings.TrimSpace(req.Note), UpdatedAt: time.Now().UTC()}
	if err := s.store.SetHMSRule(r.Context(), rule); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.SetRule(code, hub.Rule{Level: req.Level, Note: rule.Note})
	s.log.Info("hms rule set", "code", code, "level", req.Level)
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(r.PathValue("code"))
	if err := s.store.DeleteHMSRule(r.Context(), code); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.SetRule(code, hub.Rule{})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if q.Has("offset") {
		offset, _ := strconv.Atoi(q.Get("offset"))
		evs, n, err := s.store.EventsPage(r.Context(), q.Get("printer"), limit, offset)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("X-Total-Count", strconv.Itoa(n))
		writeJSON(w, http.StatusOK, evs)
		return
	}
	evs, err := s.store.ListEvents(r.Context(), q.Get("printer"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, evs)
}

// handleWS sends a full snapshot, then every hub message as JSON.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context()) // we never read; this handles pings and close frames

	updates, unsubscribe := s.hub.Subscribe()
	defer unsubscribe()

	write := func(v any) error {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return wsjson.Write(wctx, c, v)
	}
	if err := write(map[string]any{"type": "snapshot", "printers": s.hub.Snapshot()}); err != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-updates:
			if !ok {
				return
			}
			if err := write(m); err != nil {
				return
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"ok": false, "error": msg})
}

// handleDataStatus reports the data folder: paths, sizes, free space, last move.
func (s *Server) handleDataStatus(w http.ResponseWriter, r *http.Request) {
	if s.data == nil {
		writeError(w, http.StatusNotFound, "not available")
		return
	}
	writeJSON(w, http.StatusOK, s.data.Status())
}

type folderRequest struct {
	Path string `json:"path"`
}

// handleDataCheck validates a new place for the data folder: {"path": "D:\FarmData"}.
func (s *Server) handleDataCheck(w http.ResponseWriter, r *http.Request) {
	var req folderRequest
	if s.data == nil || json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {path}")
		return
	}
	p, err := s.data.CheckMove(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": p, "free_bytes": datadir.FreeBytes(p)})
}

// handleDataMove moves the data folder: the server stops, moves everything,
// updates the config file and starts again (the UI reconnects by itself).
func (s *Server) handleDataMove(w http.ResponseWriter, r *http.Request) {
	var req folderRequest
	if s.data == nil || json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {path}")
		return
	}
	p, err := s.data.RequestMove(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.log.Info("data folder move accepted", "to", p)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "path": p})
}

// handleFolders lists the server's folders for the folder picker (?path=, empty = disks).
func (s *Server) handleFolders(w http.ResponseWriter, r *http.Request) {
	l, err := datadir.Browse(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) groups() groups.Source {
	return groups.Source{Printers: s.hub.Snapshot, Store: s.store}
}

// handleGroups lists printer groups: all printers, one per model, then the user's.
func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	list, err := s.groups().List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleSaveGroup creates (POST) or replaces (PUT) a user group: {"name", "printer_ids"}.
func (s *Server) handleSaveGroup(w http.ResponseWriter, r *http.Request) {
	var g store.Group
	if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	g.ID = r.PathValue("id")
	if g.ID != "" && !strings.HasPrefix(g.ID, "grp-") {
		writeError(w, http.StatusBadRequest, "groups of all printers and of a model are automatic")
		return
	}
	if len(g.Name) > 64 {
		writeError(w, http.StatusBadRequest, "name too long (max 64)")
		return
	}
	for _, id := range g.PrinterIDs {
		if _, ok := s.hub.Get(id); !ok {
			writeError(w, http.StatusBadRequest, "unknown printer "+id)
			return
		}
	}
	switch err := s.store.SaveGroup(r.Context(), &g); {
	case errors.Is(err, store.ErrGroupName):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, store.ErrGroupNotFound):
		writeError(w, http.StatusNotFound, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	code := http.StatusOK
	if r.Method == http.MethodPost {
		code = http.StatusCreated
	}
	writeJSON(w, code, groups.Group{ID: g.ID, Name: g.Name, Kind: groups.KindCustom, PrinterIDs: g.PrinterIDs})
}

// handleDeleteGroup removes a user group; the printers stay in the farm.
func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	switch err := s.store.DeleteGroup(r.Context(), r.PathValue("id")); {
	case errors.Is(err, store.ErrGroupNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// BedKeeper knows which printers still have a print on the bed (jobs.Tracker).
type BedKeeper interface {
	BedClear(ctx context.Context, printerID, reason string, rejected bool, good *int, kinds []int) error
	SetGood(ctx context.Context, jobID int64, good int, kinds []int) error
	StopReason(ctx context.Context, jobID int64, reason string) error
	MarkBad(ctx context.Context, jobID int64, reason string, reprint bool) error
	UnmarkBad(ctx context.Context, jobID int64) error
}

// UseBed enables the "bed is clear" confirmation.
func (s *Server) UseBed(b BedKeeper) { s.bed = b }

func (s *Server) handleBedClear(w http.ResponseWriter, r *http.Request) {
	if s.bed == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	var req struct {
		Reason string `json:"reason"`
		// Rejected: the printer finished the print but it came out bad; the
		// reason says what is wrong.
		Rejected bool `json:"rejected"`
		// Good: how many pieces of a serial print are good (left out = as counted).
		Good *int `json:"good"`
		// Kinds: the good pieces of every kind when the plate holds several.
		Kinds []int `json:"kinds"`
		// Force: a person looked, the printer is not asked what it sees.
		Force bool `json:"force"`
		// Parts: only these things of the finished print are bad (keys of
		// GET /api/jobs/{id}/parts); the task prints them again.
		Parts []string `json:"parts"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req) // the body is optional
	if s.plates != nil && req.Force {
		s.plates.Vouch(r.PathValue("id"))
	} else if s.plates != nil {
		// Pressed by habit with the print still on the bed, the next print
		// would drive the nozzle into it: the printer looks first.
		if err := s.plates.BedFree(r.Context(), r.PathValue("id")); err != nil {
			code := "bed_unknown"
			if errors.Is(err, plates.ErrOnBed) {
				code = "bed_not_clear"
			}
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error(), "code": code})
			return
		}
	}
	if len(req.Parts) > 0 {
		st, _ := s.hub.Get(r.PathValue("id"))
		if st.BedJob == nil || s.queue == nil {
			writeError(w, http.StatusConflict, jobs.ErrNotFinished.Error())
			return
		}
		// Marked before (the bed was asked about again): only the bed is left.
		if _, err := s.queue.MarkParts(r.Context(), st.BedJob.JobID, req.Parts, req.Reason, true); err != nil && !errors.Is(err, store.ErrPartsBad) {
			partsError(w, err)
			return
		}
		req.Rejected, req.Reason = false, ""
	}
	if err := s.bed.BedClear(r.Context(), r.PathValue("id"), req.Reason, req.Rejected, req.Good, req.Kinds); err != nil {
		code := http.StatusNotFound
		if errors.Is(err, jobs.ErrReasonNeeded) || errors.Is(err, jobs.ErrNotFinished) || goodRefused(err) {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleErrorChecked: a person looked at a printer that reports an error and
// found it fit to print; the error does not stop the farm on it any more.
func (s *Server) handleErrorChecked(w http.ResponseWriter, r *http.Request) {
	if err := s.hub.CheckError(r.PathValue("id"), r.PathValue("code")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func goodRefused(err error) bool {
	return errors.Is(err, store.ErrNotSerial) || errors.Is(err, store.ErrGoodPieces) ||
		errors.Is(err, store.ErrKindsNeeded) || errors.Is(err, store.ErrJobRunning) || errors.Is(err, store.ErrJobRejected)
}

// handleJobGood sets how many pieces of a serial print are good (PUT {"good"},
// or {"kinds": [n, ...]} when the plate holds several kinds).
func (s *Server) handleJobGood(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Good  *int  `json:"good"`
		Kinds []int `json:"kinds"`
	}
	if err != nil || json.NewDecoder(r.Body).Decode(&req) != nil || (req.Good == nil && req.Kinds == nil) {
		writeError(w, http.StatusBadRequest, "need {good}")
		return
	}
	if req.Good == nil {
		req.Good = new(int)
	}
	if s.bed == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	switch err := s.bed.SetGood(r.Context(), id, *req.Good, req.Kinds); {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "no such print")
	case goodRefused(err):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleJobBad marks a finished print found bad afterwards (POST
// {"reason", "reprint"}) or takes the mark back (DELETE).
func (s *Server) handleJobBad(w http.ResponseWriter, r *http.Request) {
	if s.bed == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad job id")
		return
	}
	if r.Method == http.MethodDelete {
		err = s.bed.UnmarkBad(r.Context(), id)
	} else {
		var req struct {
			Reason  string `json:"reason"`
			Reprint bool   `json:"reprint"`
			// Parts: only these things of the print are bad.
			Parts []string `json:"parts"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeError(w, http.StatusBadRequest, "need {reason, reprint}")
			return
		}
		if len(req.Parts) > 0 {
			if !s.queueReady(w) {
				return
			}
			if _, err := s.queue.MarkParts(r.Context(), id, req.Parts, req.Reason, req.Reprint); err != nil {
				partsError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		err = s.bed.MarkBad(r.Context(), id, req.Reason, req.Reprint)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, jobs.ErrReasonNeeded), errors.Is(err, jobs.ErrNotFinished), errors.Is(err, store.ErrNotRejected):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleStopReason records why a person stopped a print.
func (s *Server) handleStopReason(w http.ResponseWriter, r *http.Request) {
	if s.bed == nil {
		writeError(w, http.StatusNotImplemented, "not available")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Reason string `json:"reason"`
	}
	if err != nil || json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {reason}")
		return
	}
	if err := s.bed.StopReason(r.Context(), id, req.Reason); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
