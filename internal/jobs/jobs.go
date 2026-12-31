// Package jobs records print jobs and cleans up after them: videos recorded during
// a print are moved from the printer to the server's media folder and linked to
// the job, and the print file is deleted from the printer after a successful print.
package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Options control the cleanup after a print.
type Options struct {
	MediaDir      string        // videos go to MediaDir/<printer id>/<job folder>/
	CollectVideos bool          // move videos recorded during the print to the server
	DeleteFile    bool          // delete the print file after a successful print
	Delay         time.Duration // wait after the print ends (the printer finishes writing videos)
}

// videoDirs are the folders where printers keep recordings and timelapses.
var videoDirs = []string{"/ipcam", "/timelapse"}

// Tracker follows hub events. Run is one goroutine; Expect may be called from others.
type Tracker struct {
	log   *slog.Logger
	hub   *hub.Hub
	store *store.Store
	sm    *storage.Manager
	opts  Options

	mu       sync.Mutex
	expected map[string]expectation // by printer: the project file the farm just sent
	sending  map[string]sendingFile // by printer: a print file being sent and started
	cleaning map[int64]bool         // jobs whose cleanup is waiting or running
	direct   map[int64]*directRead  // prints not sent by the farm whose file is to be read
	ctx      context.Context        // of Run
	usageMu  sync.Mutex             // the estimate and the outcome of a job are written one after the other
	snap     Snapshotter            // camera for the end-of-print photo (nil = none)

	// synced: printers whose state was compared with the open job since the
	// server started or the printer came back online (Run goroutine only).
	synced map[string]bool
	// plateRefused: printers whose current print the printer refused for a
	// wrong plate (it pauses before printing); Run goroutine only.
	plateRefused map[string]bool
	// lastShot: printers whose current print was photographed on its last layer.
	lastShot map[string]bool
	// earlier: printers whose current print was seen on a layer before its last one.
	earlier map[string]bool
	// runStart is when Run began; offChecked: open jobs already checked for an
	// end while the server was off (Run goroutine only).
	runStart   time.Time
	offChecked map[int64]bool
}

// retryFor is how old an ended job may be to have a missed cleanup done later
// (a printer may stay off over a long weekend).
const retryFor = 7 * 24 * time.Hour

// expectation is a print the farm sent and the printer has not started yet.
type expectation struct {
	store.JobLink
	at time.Time
}

// expectFor is how long a sent print waits to be matched with the job start.
const expectFor = 30 * time.Minute

// Expect records that the farm sent a project file to a printer: the next job
// started there is linked to it.
func (t *Tracker) Expect(printerID string, l store.JobLink) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.expected == nil {
		t.expected = map[string]expectation{}
	}
	t.expected[printerID] = expectation{JobLink: l, at: time.Now()}
}

// sendingFile is a print file the farm is writing to a printer and starting.
type sendingFile struct {
	name string
	at   time.Time
}

// Sending marks a print file being written to a printer: until its print has
// started (or expectFor has passed) no cleanup deletes a file of that name.
// A plate printed again on the same printer gets the same name as the print
// before, whose cleanup may come late.
func (t *Tracker) Sending(printerID, name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sending == nil {
		t.sending = map[string]sendingFile{}
	}
	t.sending[printerID] = sendingFile{name: path.Base("/" + name), at: time.Now()}
}

// inUse says why a print file of a printer must stay ("" = it may go): it is
// being sent, or the printer prints a file of that name now.
func (t *Tracker) inUse(ctx context.Context, j *store.Job, f printer.FileEntry) string {
	t.mu.Lock()
	sf, ok := t.sending[j.PrinterID]
	t.mu.Unlock()
	if ok && time.Since(sf.at) < expectFor && sf.name == f.Name {
		return "a new print of the same name is being sent"
	}
	if st, ok := t.hub.Get(j.PrinterID); ok && st.State != printer.StateIdle && st.State != printer.StateFinished &&
		st.State != printer.StateFailed && st.File != "" && path.Base("/"+st.File) == f.Name {
		return "the printer prints a file of the same name now"
	}
	if open, err := t.store.OpenJob(ctx, j.PrinterID); err == nil && open != nil && open.ID != j.ID &&
		open.File != "" && path.Base("/"+open.File) == f.Name {
		return "a newer print uses a file of the same name"
	}
	return ""
}

func (t *Tracker) takeExpected(printerID string) (expectation, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.expected[printerID]
	delete(t.expected, printerID)
	return e, ok && time.Since(e.at) < expectFor
}

// New creates a tracker.
func New(log *slog.Logger, h *hub.Hub, st *store.Store, sm *storage.Manager, opts Options) *Tracker {
	if opts.Delay == 0 {
		opts.Delay = 3 * time.Minute
	}
	return &Tracker{log: log, hub: h, store: st, sm: sm, opts: opts}
}

// Run processes print start/end events until ctx ends.
func (t *Tracker) Run(ctx context.Context) {
	updates, unsubscribe := t.hub.Subscribe()
	defer unsubscribe()
	retry := time.NewTicker(time.Minute)
	defer retry.Stop()
	t.runStart = time.Now()
	t.ctx = ctx
	t.retryCleanups(ctx)
	if beds, err := t.store.BedJobs(ctx); err == nil {
		for _, b := range beds {
			bj := &printer.BedJob{JobID: b.JobID, Name: b.Name, Result: b.Result, Since: b.Since, PrinterReason: b.PrinterReason}
			t.pieces(ctx, bj)
			t.hub.SetBedJob(b.PrinterID, bj)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-retry.C:
			t.readDirects(ctx)
			t.closeEndedWhileOff(ctx)
			t.retryCleanups(ctx)
			t.deleteLeftFiles(ctx)
		case m, ok := <-updates:
			if !ok {
				return
			}
			if m.Type == "status" && m.Printer != nil {
				if m.Printer.PrintError == printer.PlateMismatch {
					if t.plateRefused == nil {
						t.plateRefused = map[string]bool{}
					}
					t.plateRefused[m.Printer.ID] = true
				}
				t.sync(ctx, *m.Printer)
				t.lastLayerPhoto(ctx, *m.Printer)
				continue
			}
			if m.Type != "event" || m.Event == nil {
				continue
			}
			switch m.Event.Kind {
			case "print_started":
				delete(t.plateRefused, m.Event.PrinterID)
				t.started(ctx, m.Event.PrinterID, false)
			case "print_finished":
				t.ended(ctx, m.Event.PrinterID, "finished")
			case "print_failed":
				t.ended(ctx, m.Event.PrinterID, "failed")
			case "print_canceled":
				t.ended(ctx, m.Event.PrinterID, "canceled")
			}
		}
	}
}

// sync compares a printer's state with its open job the first time the
// printer is seen (after the server started or the printer came back online):
// no start or end events come for what happened while it was not seen. A
// print running now is recorded with an unseen start; an open job whose
// print is over is closed with what the printer reports.
func (t *Tracker) sync(ctx context.Context, st printer.Status) {
	if t.synced == nil {
		t.synced = map[string]bool{}
	}
	if !st.Online {
		delete(t.synced, st.ID)
		return
	}
	if t.synced[st.ID] || st.State == printer.StateUnknown || st.State == printer.StateOffline {
		return
	}
	t.synced[st.ID] = true
	open, err := t.store.OpenJob(ctx, st.ID)
	if err != nil {
		t.log.Error("job sync", "printer", st.ID, "err", err)
		return
	}
	same := open != nil && sameJob(open, st)
	switch st.State {
	case printer.StatePrinting, printer.StatePaused:
		if same {
			// still the print the server knows (after a restart: show its plate)
			if u, err := t.store.JobUsageOf(ctx, open.ID); err == nil {
				t.hub.SetJobPlate(st.ID, jobPlate(u.Plate, u.PlateName))
			}
			t.watchDirect(open, &st)
			return
		}
		t.log.Info("print found running, its start was not seen", "printer", st.ID, "name", st.Job)
		t.started(ctx, st.ID, true) // closes an older open job as unknown
	case printer.StateFinished, printer.StateFailed:
		if open == nil {
			t.correctEstimated(ctx, st)
			return
		}
		if !same { // another print came and went: its end is all that is known
			t.closeOld(ctx, open)
			return
		}
		result := "finished"
		if st.State == printer.StateFailed {
			result = "failed"
			if printer.Canceled(st) {
				result = "canceled"
			}
		}
		// It ended while the server was off: at about the slicer's time.
		at, estimated := t.estimatedEnd(ctx, open, time.Now())
		if !estimated {
			at = time.Now()
		}
		t.log.Info("print ended while not seen", "printer", st.ID, "job", open.ID, "result", result, "end_estimated", estimated)
		t.endedAt(ctx, st.ID, result, at)
		mark := t.store.SetJobEndUnseen
		if estimated {
			mark = t.store.SetJobEndEstimated
		}
		if err := mark(ctx, open.ID); err != nil {
			t.log.Error("job end unseen", "job", open.ID, "err", err)
		}
	case printer.StateIdle:
		if open == nil {
			return
		}
		// The print is over and the printer does not say how (it was
		// switched off and on). Ended while the server was off: taken as
		// finished by the slicer's time; else not known.
		t.closeOld(ctx, open)
	}
}

// closeOld closes a job whose print is over without the printer saying how: as
// finished, with its filament, when it ended while the server was off (by the
// slicer's time), else as unknown.
func (t *Tracker) closeOld(ctx context.Context, open *store.Job) {
	if at, ok := t.estimatedEnd(ctx, open, time.Now()); ok {
		t.closeEstimated(ctx, open, at)
		return
	}
	t.hub.SetJobPlate(open.PrinterID, nil)
	t.endUnseen(ctx, open.ID, "unknown")
}

// endUnseen closes a job whose end was not seen.
func (t *Tracker) endUnseen(ctx context.Context, jobID int64, result string) {
	t.log.Info("job closed, its end was not seen", "job", jobID, "result", result)
	if err := t.store.EndJob(ctx, jobID, result, "", time.Now()); err != nil {
		t.log.Error("job end", "job", jobID, "err", err)
		return
	}
	if err := t.store.SetJobEndUnseen(ctx, jobID); err != nil {
		t.log.Error("job end unseen", "job", jobID, "err", err)
	}
}

// sameJob tells whether the printer still runs the print of an open job
// (by its name; an empty name on either side counts as the same).
func sameJob(j *store.Job, st printer.Status) bool {
	return j.Name == "" || st.Job == "" || j.Name == st.Job
}

// started records a new job; unseen when the print was found already running.
func (t *Tracker) started(ctx context.Context, id string, unseen bool) {
	st, ok := t.hub.Get(id)
	if !ok {
		return
	}
	// A job left open (server stopped, print outcome missed) is closed first.
	open, err := t.store.OpenJob(ctx, id)
	if err == nil && open != nil {
		t.closeOld(ctx, open)
	}
	// A print started at the printer itself: the bed was cleared there.
	if st.BedJob != nil || open != nil {
		t.setBed(ctx, id, nil)
	}
	// A print the farm did not send was started at the printer or from a slicer.
	j := &store.Job{PrinterID: id, Name: st.Job, File: st.File, StartedAt: time.Now(), Source: store.SourceDirect,
		StartUnseen: unseen}
	var link store.JobLink
	t.mu.Lock()
	delete(t.sending, id)
	delete(t.earlier, id)
	delete(t.lastShot, id)
	t.mu.Unlock()
	if e, ok := t.takeExpected(id); ok {
		link = e.JobLink
		j.Source = store.SourceFarm
		j.ProjectID, j.ProjectFileID, j.ProjectRun, j.Timelapse = e.ProjectID, e.FileID, e.Run, e.Timelapse
		j.TaskID, j.TaskPlate, j.TaskPieces, j.TaskKinds, j.TaskKindG = e.TaskID, e.Plate, e.Pieces, e.Kinds, e.KindG
		if j.File == "" || strings.HasPrefix(j.File, "/data/") { // H2D reports the plate inside the 3mf
			j.File = e.Path
		}
	}
	if t.opts.CollectVideos {
		j.Snapshot = t.snapshot(ctx, id)
	}
	if err := t.store.StartJob(ctx, j); err != nil {
		t.log.Error("job start", "printer", id, "err", err)
		return
	}
	if unseen {
		t.estimateStart(ctx, j, st, time.Now(), 0)
	}
	plan := store.JobPlan{Model: groups.ModelOf(st)}
	if link.Plan != nil {
		plan = *link.Plan
	}
	// The plate on the printer now, for every print (also those started at
	// the printer); a plate read or set during the print replaces it (plates).
	if st.Plate != nil && st.Plate.Type != "" {
		plan.BuildPlate, plan.PlateUnit, plan.PlateSide = st.Plate.Type, st.Plate.Unit, st.Plate.Side
	}
	if err := t.store.SetJobPlan(ctx, j.ID, plan); err != nil {
		t.log.Error("job plan", "job", j.ID, "err", err)
	}
	t.hub.SetJobPlate(id, jobPlate(plan.Plate, plan.PlateName))
	if len(link.Picture) > 0 {
		t.slicedPicture(ctx, *j, st.Label, link.Picture)
	}
	t.watchDirect(j, &st)
	t.log.Info("job started", "printer", id, "job", j.ID, "source", j.Source, "start_unseen", unseen, "name", j.Name, "file", j.File, "project", j.ProjectID,
		"videos_known", len(j.Snapshot), "build_plate", plan.BuildPlate)
}

// snapshot records the size of every video file; nil when the storage is unavailable.
func (t *Tracker) snapshot(ctx context.Context, id string) map[string]int64 {
	snap := map[string]int64{}
	for _, dir := range videoDirs {
		files, err := t.sm.Tree(ctx, id, dir)
		if err != nil {
			t.log.Warn("job video snapshot failed", "printer", id, "err", err)
			return nil
		}
		for _, f := range files {
			snap[f.Path] = f.Size
		}
	}
	return snap
}

// jobPlate is the plate a print is, nil when not known.
func jobPlate(plate int, name string) *printer.JobPlate {
	if plate <= 0 {
		return nil
	}
	return &printer.JobPlate{Plate: plate, Name: name}
}

func (t *Tracker) ended(ctx context.Context, id, result string) {
	t.endedAt(ctx, id, result, time.Now())
}

// endedAt records the end of the open job of a printer at a time.
func (t *Tracker) endedAt(ctx context.Context, id, result string, at time.Time) {
	t.hub.SetJobPlate(id, nil)
	j, err := t.store.OpenJob(ctx, id)
	if err != nil || j == nil {
		t.log.Info("print ended without a recorded start", "printer", id, "result", result)
		return
	}
	st, _ := t.hub.Get(id)
	file := st.File
	if file == "" {
		file = j.File
	}
	if err := t.store.EndJob(ctx, j.ID, result, file, at); err != nil {
		t.log.Error("job end", "printer", id, "err", err)
		return
	}
	t.recordUsage(ctx, j.ID, result, st)
	j.Result, j.File = result, file
	if j.Name == "" {
		j.Name = st.Job
	}
	t.log.Info("job ended", "printer", id, "job", j.ID, "result", result)
	t.mu.Lock()
	delete(t.earlier, id)
	shot := t.lastShot[id]
	delete(t.lastShot, id)
	t.mu.Unlock()
	if result != "finished" || !shot { // a finished print has its photo from the last layer
		go t.endPhoto(ctx, *j, st.Label, time.Now())
	}
	// A queue print that finished counts as done; a failed one is printed again.
	if task, plate, err := t.store.JobTask(ctx, j.ID); err == nil && task > 0 && result == "finished" {
		if err := t.store.CountTaskJob(ctx, j.ID); err != nil {
			t.log.Error("task plate printed", "task", task, "plate", plate, "err", err)
		}
	}
	var why string
	if result == "failed" {
		why = printerReason(st)
		j.PrinterReason = why
		if err := t.store.SetJobPrinterReason(ctx, j.ID, why); err != nil {
			t.log.Error("printer reason", "job", j.ID, "err", err)
		}
	}
	if st.PrintError == printer.PlateMismatch || t.plateRefused[id] {
		// The printer refused the plate before printing (and the farm or a
		// person stopped it): the bed is empty, the reason is known.
		delete(t.plateRefused, id)
		t.log.Info("print refused for the plate, nothing on the bed", "printer", id, "job", j.ID)
		if err := t.store.SetJobStopReason(ctx, j.ID, "wrong build plate (refused by the printer before printing)"); err != nil {
			t.log.Error("stop reason", "job", j.ID, "err", err)
		}
	} else {
		t.setBed(ctx, id, &printer.BedJob{JobID: j.ID, Name: j.Name, Result: result, Since: at, PrinterReason: why})
	}
	if todo := attention(st.Errors); todo != "" {
		j.Attention = todo
		t.hub.Emit(printer.Event{PrinterID: id, Time: time.Now(), Kind: "attention_needed",
			Message: fmt.Sprintf("after print %q: %s", j.Name, todo), Data: map[string]any{"job_id": j.ID}})
	}
	if !t.claim(j.ID) {
		return
	}
	go func() {
		defer t.release(j.ID)
		select {
		case <-ctx.Done():
			return
		case <-time.After(t.opts.Delay):
		}
		t.cleanup(ctx, j)
	}()
}

// claim marks a job's cleanup as taken; false when it already is.
func (t *Tracker) claim(id int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cleaning == nil {
		t.cleaning = map[int64]bool{}
	}
	if t.cleaning[id] {
		return false
	}
	t.cleaning[id] = true
	return true
}

func (t *Tracker) release(id int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.cleaning, id)
}

// retryCleanups does the cleanup of recent jobs that ended while the server
// stopped before the cleanup ran, once their printer is online.
func (t *Tracker) retryCleanups(ctx context.Context) {
	jobs, err := t.store.PendingCleanups(ctx, time.Now().Add(-retryFor))
	if err != nil {
		t.log.Error("pending cleanups", "err", err)
		return
	}
	for _, j := range jobs {
		if time.Since(j.EndedAt) < t.opts.Delay {
			continue // the normal cleanup is still waiting
		}
		if st, ok := t.hub.Get(j.PrinterID); !ok || !st.Online {
			continue
		}
		if !t.claim(j.ID) {
			continue
		}
		t.log.Info("missed cleanup", "printer", j.PrinterID, "job", j.ID)
		go func(j *store.Job) {
			defer t.release(j.ID)
			t.cleanup(ctx, j)
		}(j)
	}
}

// cleanup runs after the delay: collect videos, delete the print file.
func (t *Tracker) cleanup(ctx context.Context, j *store.Job) {
	defer power.Begin("after-print cleanup of " + j.Name)()
	var notes []string
	if j.Attention != "" {
		notes = append(notes, j.Attention)
	}
	t.lastDirectRead(ctx, j) // before the file goes
	if t.opts.CollectVideos {
		notes = append(notes, t.collectVideos(ctx, j))
	}
	// Files the farm sent are always removed (the project keeps its copy); other
	// files stay after a failed print so they can be printed again.
	if t.opts.DeleteFile && (j.Result == "finished" || j.ProjectID > 0) {
		notes = append(notes, t.deletePrintFile(ctx, j))
	}
	var parts []string
	for _, n := range notes {
		if n != "" {
			parts = append(parts, n)
		}
	}
	summary := strings.Join(parts, "; ")
	if summary == "" {
		// Recorded so the cleanup is known to have run.
		_ = t.store.SetJobCleanup(ctx, j.ID, "nothing to clean up")
		return
	}
	_ = t.store.SetJobCleanup(ctx, j.ID, summary)
	t.hub.Emit(printer.Event{PrinterID: j.PrinterID, Kind: "job_cleanup",
		Message: fmt.Sprintf("after print %q: %s", j.Name, summary), Data: map[string]any{"job_id": j.ID}})
}

func (t *Tracker) collectVideos(ctx context.Context, j *store.Job) string {
	if j.Snapshot == nil {
		return "videos not collected: the print start was not observed"
	}
	var fresh, thumbs []printer.FileEntry
	for _, dir := range videoDirs {
		files, err := t.sm.Tree(ctx, j.PrinterID, dir)
		if err != nil {
			return "videos not collected: " + err.Error()
		}
		for _, f := range files {
			if f.Protected {
				continue
			}
			if old, ok := j.Snapshot[f.Path]; ok && old == f.Size {
				continue
			}
			if isImage(f.Name) {
				thumbs = append(thumbs, f) // preview pictures of the videos: not kept
			} else {
				fresh = append(fresh, f)
			}
		}
	}
	var notes []string
	if len(fresh) > 0 {
		dest := filepath.Join(t.opts.MediaDir, storage.SafeName(j.PrinterID), JobFolder(j))
		var saved []string
		failed := 0
		var bytes int64
		_, err := t.sm.Archive(ctx, j.PrinterID, fresh, dest, fmt.Sprintf("videos of job %d", j.ID), func(a storage.Archived) {
			if a.Local == "" {
				failed++
				return
			}
			bytes += a.Size
			m := &store.Media{PrinterID: j.PrinterID, JobID: j.ID, Kind: a.Kind, Name: filepath.Base(a.Local),
				Source: a.Source, Path: a.Local, Size: a.Size, CreatedAt: time.Now()}
			if err := t.store.AddMedia(ctx, m); err != nil {
				t.log.Error("media record", "err", err)
			}
			rel, err := filepath.Rel(t.opts.MediaDir, a.Local)
			if err != nil {
				rel = a.Local
			}
			saved = append(saved, a.Kind+" "+filepath.ToSlash(rel))
		})
		if err != nil {
			return "videos not collected: " + err.Error()
		}
		if len(saved) > 0 {
			notes = append(notes, fmt.Sprintf("saved to media (%.1f MB): %s", float64(bytes)/1e6, strings.Join(saved, ", ")))
		}
		if failed > 0 {
			notes = append(notes, fmt.Sprintf("%d video file(s) not saved", failed))
		}
	}
	if j.Timelapse && !hasTimelapse(fresh) {
		notes = append(notes, "a timelapse was asked for, but the printer made none")
	}
	if len(thumbs) > 0 {
		paths := make([]string, len(thumbs))
		for i, f := range thumbs {
			paths[i] = f.Path
		}
		if _, _, err := t.sm.Delete(ctx, j.PrinterID, paths); err != nil {
			t.log.Warn("video previews not deleted", "printer", j.PrinterID, "err", err)
		}
	}
	return strings.Join(notes, "; ")
}

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".bmp":
		return true
	}
	return false
}

func hasTimelapse(files []printer.FileEntry) bool {
	for _, f := range files {
		if strings.HasPrefix(f.Path, "/timelapse/") {
			return true
		}
	}
	return false
}

// JobFolder is the media folder name of a job: 2026-12-01_1530_job12_name.
func JobFolder(j *store.Job) string {
	name := storage.SafeName(j.Name)
	if len(name) > 60 {
		name = name[:60]
	}
	return fmt.Sprintf("%s_job%d_%s", j.StartedAt.Local().Format("2006-01-02_1504"), j.ID, name)
}

// deletePrintFile finds the printed file on the storage and deletes it.
func (t *Tracker) deletePrintFile(ctx context.Context, j *store.Job) string {
	files, err := t.sm.Tree(ctx, j.PrinterID, "/")
	if err != nil {
		return "print file not deleted: " + err.Error()
	}
	f := matchPrintFile(files, j.File, j.Name)
	if f == nil {
		return "print file not found on the printer"
	}
	if why := t.inUse(ctx, j, *f); why != "" {
		t.log.Info("print file kept", "printer", j.PrinterID, "job", j.ID, "file", f.Name, "why", why)
		return "print file kept: " + why
	}
	if st, ok := t.hub.Get(j.PrinterID); ok && busy(st.State) {
		// The next print started before the cleanup: the printer refuses to
		// delete print files now, so the file is deleted when it stops.
		if err := t.store.SetJobFileLeft(ctx, j.ID, f.Path); err != nil {
			return "print file not deleted: " + err.Error()
		}
		t.log.Info("print file left for later", "printer", j.PrinterID, "job", j.ID, "file", f.Name)
		return waitNote
	}
	n, rejected, err := t.sm.Delete(ctx, j.PrinterID, []string{f.Path})
	switch {
	case err != nil:
		return "print file not deleted: " + err.Error()
	case n == 0 && len(rejected) > 0:
		return "print file not deleted: " + rejected[0].Reason
	case n == 0:
		return "print file not deleted"
	}
	return "print file " + f.Name + " deleted"
}

// waitNote is the cleanup note of a print file left until the printer stops
// printing; oldWaitNote is how such a file was noted before it was retried.
const (
	waitNote    = "print file waits until the printer stops printing"
	oldWaitNote = "print file not deleted: print files cannot be deleted while the printer is printing"
)

// busy says whether a printer in this state refuses to delete print files.
func busy(s printer.State) bool {
	return s == printer.StatePrinting || s == printer.StatePaused || s == printer.StatePreparing
}

// deleteLeftFiles deletes the print files left because the printer was
// printing the next job, on every printer that has stopped printing.
func (t *Tracker) deleteLeftFiles(ctx context.Context) {
	if power.Stopping() {
		return // after the next start
	}
	left, err := t.store.LeftFiles(ctx)
	if err != nil {
		t.log.Error("left print files", "err", err)
		return
	}
	for _, l := range left {
		if st, ok := t.hub.Get(l.PrinterID); !ok || !st.Online || busy(st.State) {
			continue
		}
		if !t.claim(l.JobID) {
			continue
		}
		go func(l store.LeftFile) {
			defer t.release(l.JobID)
			t.deleteLeftFile(ctx, l)
		}(l)
	}
}

func (t *Tracker) deleteLeftFile(ctx context.Context, l store.LeftFile) {
	defer power.Begin("deleting the left print file of " + l.Name)()
	files, err := t.sm.Tree(ctx, l.PrinterID, "/")
	if err != nil {
		return // tried again next minute
	}
	var note string
	f := matchPrintFile(files, l.File, l.Name)
	switch {
	case f == nil:
		note = "print file already gone from the printer"
	default:
		if why := t.inUse(ctx, &store.Job{ID: l.JobID, PrinterID: l.PrinterID}, *f); why != "" {
			note = "print file kept: " + why
			break
		}
		n, _, err := t.sm.Delete(ctx, l.PrinterID, []string{f.Path})
		if err != nil || n == 0 {
			return // the printer started again or did not answer: next minute
		}
		note = "print file " + f.Name + " deleted"
	}
	cleanup := strings.Replace(strings.Replace(l.Cleanup, waitNote, note, 1), oldWaitNote, note, 1)
	if cleanup == l.Cleanup {
		cleanup = strings.TrimPrefix(l.Cleanup+"; "+note, "; ")
	}
	_ = t.store.SetJobCleanup(ctx, l.JobID, cleanup)
	_ = t.store.SetJobFileLeft(ctx, l.JobID, "")
	t.log.Info("left print file done", "printer", l.PrinterID, "job", l.JobID, "note", note)
	t.hub.Emit(printer.Event{PrinterID: l.PrinterID, Kind: "job_cleanup",
		Message: fmt.Sprintf("after print %q: %s", l.Name, note), Data: map[string]any{"job_id": l.JobID}})
}

// matchPrintFile picks the print file of a job: by the path the printer reported,
// else by its base name, else by the job name with the usual extensions.
func matchPrintFile(files []printer.FileEntry, file, name string) *printer.FileEntry {
	prints := []printer.FileEntry{}
	for _, f := range files {
		if f.Category == printer.CatPrints && !f.Protected {
			prints = append(prints, f)
		}
	}
	if file != "" && !strings.HasPrefix(file, "/data/") { // /data/Metadata/... is inside a 3mf
		clean := path.Clean("/" + file)
		for i := range prints {
			if prints[i].Path == clean {
				return &prints[i]
			}
		}
		base := path.Base(clean)
		for i := range prints {
			if prints[i].Name == base {
				return &prints[i]
			}
		}
	}
	if name != "" {
		for _, ext := range []string{".gcode.3mf", ".3mf", ".gcode", ".lac"} {
			for i := range prints {
				if strings.EqualFold(prints[i].Name, name+ext) {
					return &prints[i]
				}
			}
		}
	}
	return nil
}

// attention lists the printer warnings and errors left at the end of a print:
// things to do before the next one (e.g. tighten a belt).
func attention(errs []printer.HMSError) string {
	var items []string
	for _, e := range errs {
		if e.Level != "warning" && e.Level != "critical" {
			continue
		}
		text := e.Text
		if text == "" {
			text = "see the printer"
		}
		items = append(items, e.Code+" "+text)
	}
	if len(items) == 0 {
		return ""
	}
	return "needs attention: " + strings.Join(items, "; ")
}

// pieces fills in the pieces and the good ones of a serial print.
func (t *Tracker) pieces(ctx context.Context, b *printer.BedJob) {
	var err error
	if b.Pieces, b.Good, err = t.store.JobPieces(ctx, b.JobID); err == nil && b.Pieces > 0 {
		var kinds []store.JobKind
		kinds, err = t.store.JobKinds(ctx, b.JobID)
		b.Kinds = nil
		for _, k := range kinds {
			b.Kinds = append(b.Kinds, printer.BedKind{Name: k.Name, Pieces: k.Pieces, Good: k.Good})
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.log.Error("pieces of the print", "job", b.JobID, "err", err)
	}
}

// setBed records (b != nil) or clears the print on the bed of a printer.
func (t *Tracker) setBed(ctx context.Context, printerID string, b *printer.BedJob) {
	var err error
	if b == nil {
		err = t.store.ClearBedJob(ctx, printerID)
	} else {
		t.pieces(ctx, b)
		err = t.store.SetBedJob(ctx, store.BedJob{PrinterID: printerID, JobID: b.JobID, Name: b.Name, Result: b.Result,
			Since: b.Since, PrinterReason: b.PrinterReason})
	}
	if err != nil {
		t.log.Error("bed state", "printer", printerID, "err", err)
	}
	t.hub.SetBedJob(printerID, b)
}

// StillOnBed takes "Bed is clear" back: the printer sees something on a bed
// the farm took for clear. The last print stands as the one to be removed.
func (t *Tracker) StillOnBed(ctx context.Context, printerID string) {
	if st, ok := t.hub.Get(printerID); !ok || st.BedJob != nil {
		return
	}
	j, err := t.store.LastJob(ctx, printerID)
	if err != nil || j == nil || j.EndedAt.IsZero() {
		t.log.Warn("something on the bed, no print known that it could be", "printer", printerID, "err", err)
		return
	}
	t.log.Info("bed not clear after all", "printer", printerID, "job", j.ID)
	t.setBed(ctx, printerID, &printer.BedJob{JobID: j.ID, Name: j.Name, Result: j.Result, Since: j.EndedAt, PrinterReason: j.PrinterReason})
	t.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "bed_not_clear", Message: "the printer still sees something on its bed"})
}

// ErrReasonNeeded is returned when a stopped print (by a person or by the
// printer) is cleared without saying why it was stopped.
var ErrReasonNeeded = errors.New("say why the print was stopped")

// ErrNotFinished is returned when a print is rejected that did not finish.
var ErrNotFinished = errors.New("only a finished print can be marked bad")

// BedClear is the user's confirmation that the print was taken off the bed.
// A stopped print needs the reason (unless it was given before); for a print
// the printer stopped itself the user confirms or completes what it reported.
// rejected: the print finished but came out bad (reason says why); a queue
// plate is then printed again. good: how many pieces of a serial print are
// good (nil = as counted: all of a finished print, none of a stopped one);
// kinds, the good pieces of every kind, stand for it when the plate holds several.
func (t *Tracker) BedClear(ctx context.Context, printerID, reason string, rejected bool, good *int, kinds []int) error {
	st, ok := t.hub.Get(printerID)
	if !ok {
		return fmt.Errorf("printer %s not found", printerID)
	}
	if rejected {
		b := st.BedJob
		if b == nil || b.Result != "finished" {
			return ErrNotFinished
		}
		reason = strings.TrimSpace(reason)
		if reason == "" || len(reason) > 500 {
			return ErrReasonNeeded
		}
		if err := t.store.RejectJob(ctx, b.JobID, reason, time.Now()); err != nil {
			return err
		}
		t.log.Info("print rejected", "printer", printerID, "job", b.JobID, "reason", reason)
		t.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "print_rejected",
			Message: fmt.Sprintf("print %q marked bad: %s", b.Name, reason), Data: map[string]any{"job_id": b.JobID}})
	} else if b := st.BedJob; b != nil && (b.Result == "canceled" || b.Result == "failed") {
		reason = strings.TrimSpace(reason)
		if reason == "" {
			if j, err := t.store.GetJob(ctx, b.JobID); err != nil || j.StopReason == "" {
				return ErrReasonNeeded
			}
		} else if err := t.StopReason(ctx, b.JobID, reason); err != nil {
			return err
		}
	}
	counts := good != nil || kinds != nil
	if b := st.BedJob; b != nil && counts && !rejected {
		// Marked bad before the printer saw it still lying there: no piece counts.
		if j, err := t.store.GetJob(ctx, b.JobID); err == nil && !j.RejectedAt.IsZero() {
			counts = false
		}
	}
	if b := st.BedJob; b != nil && counts && !rejected {
		n := 0
		if good != nil {
			n = *good
		}
		if err := t.SetGood(ctx, b.JobID, n, kinds); err != nil {
			return err
		}
	}
	t.setBed(ctx, printerID, nil)
	t.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "bed_clear", Message: "bed cleared, ready for the next print"})
	return nil
}

// SetGood sets how many pieces of a serial print are good; the queue prints
// what is missing. kinds, the good pieces of every kind, stand for good when
// the plate holds several.
func (t *Tracker) SetGood(ctx context.Context, jobID int64, good int, kinds []int) error {
	if err := t.store.SetJobGood(ctx, jobID, good, kinds); err != nil {
		return err
	}
	t.log.Info("good pieces", "job", jobID, "good", good, "kinds", kinds)
	return nil
}

// MarkBad records that a finished print was found bad after it left the bed
// (also long after). reprint takes a queue print back from its task plate, so
// the plate is printed once more.
func (t *Tracker) MarkBad(ctx context.Context, jobID int64, reason string, reprint bool) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return ErrReasonNeeded
	}
	j, err := t.store.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	if j.Result != "finished" {
		return ErrNotFinished
	}
	if err := t.store.MarkJobBad(ctx, jobID, reason, time.Now(), reprint); err != nil {
		return err
	}
	t.log.Info("print marked bad afterwards", "printer", j.PrinterID, "job", jobID, "reason", reason, "reprint", reprint)
	t.hub.Emit(printer.Event{PrinterID: j.PrinterID, Time: time.Now(), Kind: "print_rejected",
		Message: fmt.Sprintf("print %q marked bad: %s", j.Name, reason), Data: map[string]any{"job_id": jobID, "reprint": reprint}})
	return nil
}

// UnmarkBad takes back a "found bad" mark made by mistake.
func (t *Tracker) UnmarkBad(ctx context.Context, jobID int64) error {
	j, err := t.store.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	if err := t.store.UnrejectJob(ctx, jobID); err != nil {
		return err
	}
	t.log.Info("bad mark taken back", "printer", j.PrinterID, "job", jobID)
	t.hub.Emit(printer.Event{PrinterID: j.PrinterID, Time: time.Now(), Kind: "print_unrejected",
		Message: fmt.Sprintf("print %q is good again (bad mark taken back)", j.Name), Data: map[string]any{"job_id": jobID}})
	return nil
}

// printerReason is what the printer reported when it stopped a print: the
// print error and the critical errors it shows.
func printerReason(st printer.Status) string {
	var parts []string
	if st.PrintError != "" {
		text := st.PrintErrorText
		if text == "" {
			text = "print error"
		}
		parts = append(parts, text+" ("+st.PrintError+")")
	}
	for _, e := range st.Errors {
		if e.Level == "critical" {
			text := e.Text
			if text == "" {
				text = "printer error"
			}
			parts = append(parts, text+" ("+e.Code+")")
		}
	}
	if len(parts) == 0 {
		return "The printer stopped the print without saying why."
	}
	return strings.Join(parts, "; ")
}

// StopReason records why a print was stopped, as confirmed by a person.
func (t *Tracker) StopReason(ctx context.Context, jobID int64, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return fmt.Errorf("the reason must be 1 to 500 characters")
	}
	j, err := t.store.GetJob(ctx, jobID)
	if err != nil {
		return fmt.Errorf("job %d not found", jobID)
	}
	if err := t.store.SetJobStopReason(ctx, jobID, reason); err != nil {
		return err
	}
	t.hub.Emit(printer.Event{PrinterID: j.PrinterID, Time: time.Now(), Kind: "stop_reason",
		Message: fmt.Sprintf("print %q was stopped because: %s", j.Name, reason), Data: map[string]any{"job_id": jobID, "result": j.Result}})
	return nil
}
