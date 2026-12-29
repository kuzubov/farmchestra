package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// A print can end while the farm server is off (the PC was switched off for
// the night): no end event comes, and when the printer is off too by the time
// the server runs again, nothing ever reports how the print ended. Such a job
// is closed as finished at its start plus the slicer's time, with the slicer's
// filament, the queue plate counted and the print on the bed. The after-print
// cleanup (videos, print file) is done once the printer is online again. When
// the printer later reports that very print as failed, the result is corrected.

// offGrace is how long after the server start printers have to connect
// before an open job of one still off is closed by its estimate.
const offGrace = 3 * time.Minute

// stopSlack is how close a printer's offline event must be to the last mark of
// a server run to count as caused by the server stopping.
const stopSlack = 2 * time.Minute

// estimatedEnd says when an open job's print ended, if it ended while the
// farm server was off: the printer was online and printing until the server
// stopped, and the start plus the slicer's time falls before the server ran
// again. ok is false when that is not so or not known (no slicer time).
func (t *Tracker) estimatedEnd(ctx context.Context, j *store.Job, now time.Time) (time.Time, bool) {
	u, err := t.store.JobUsageOf(ctx, j.ID)
	if err != nil || u == nil || u.EstTimeS <= 0 {
		return time.Time{}, false
	}
	end := j.StartedAt.Add(time.Duration(u.EstTimeS) * time.Second)
	if !end.Before(now) {
		return time.Time{}, false
	}
	evs, err := t.store.EventsOfKinds(ctx, []string{"offline"}, j.StartedAt, now)
	if err != nil {
		return time.Time{}, false
	}
	runs, err := t.store.ServerRuns(ctx, j.StartedAt.Add(-time.Minute), now.Add(time.Minute))
	if err != nil {
		return time.Time{}, false
	}
	return endWhileOff(j.PrinterID, j.StartedAt, end, evs, runs, t.runStart)
}

// endWhileOff is the check of estimatedEnd: the printer's last offline event
// after the start must be the server stopping (a run's last mark close to it),
// with no other offline before the print's end, and the next server start
// (from the runs, or serverStart) must come after the estimated end.
func endWhileOff(printerID string, start, end time.Time, evs []store.EventAt, runs []store.ServerRun, serverStart time.Time) (time.Time, bool) {
	var off time.Time
	for _, e := range evs {
		if e.PrinterID == printerID && e.Kind == "offline" && e.At.After(start) {
			off = e.At
		}
	}
	if off.IsZero() || !off.Before(end) {
		return time.Time{}, false // not seen going off, or seen until after the end
	}
	atStop := false
	next := serverStart
	for _, r := range runs {
		if d := off.Sub(r.Seen); d > -stopSlack && d < stopSlack {
			atStop = true
		}
		if r.Start.After(off.Add(stopSlack)) && (next.IsZero() || r.Start.Before(next)) {
			next = r.Start
		}
	}
	if !atStop || next.IsZero() || !end.Before(next) {
		return time.Time{}, false
	}
	return end, true
}

// closeEndedWhileOff closes the open jobs of printers still off a while after
// the server started whose print ended while the server was off.
func (t *Tracker) closeEndedWhileOff(ctx context.Context) {
	if t.runStart.IsZero() || time.Since(t.runStart) < offGrace {
		return
	}
	open, err := t.store.OpenJobs(ctx)
	if err != nil {
		t.log.Error("open jobs", "err", err)
		return
	}
	for _, j := range open {
		if t.offChecked[j.ID] || t.synced[j.PrinterID] {
			continue
		}
		if st, ok := t.hub.Get(j.PrinterID); !ok || st.Online {
			continue // the printer tells itself (sync)
		}
		if t.offChecked == nil {
			t.offChecked = map[int64]bool{}
		}
		t.offChecked[j.ID] = true
		at, ok := t.estimatedEnd(ctx, j, time.Now())
		if !ok {
			continue
		}
		t.closeEstimated(ctx, j, at)
	}
}

// closeEstimated closes a job as finished at its estimated end.
func (t *Tracker) closeEstimated(ctx context.Context, j *store.Job, at time.Time) {
	t.hub.SetJobPlate(j.PrinterID, nil)
	if err := t.store.EndJob(ctx, j.ID, "finished", "", at); err != nil {
		t.log.Error("job end", "job", j.ID, "err", err)
		return
	}
	if err := t.store.SetJobEndEstimated(ctx, j.ID); err != nil {
		t.log.Error("job end estimated", "job", j.ID, "err", err)
	}
	// Nothing of what the printer reports now is about this print.
	t.recordUsage(ctx, j.ID, "finished", printer.Status{ID: j.PrinterID})
	if task, plate, err := t.store.JobTask(ctx, j.ID); err == nil && task > 0 {
		if err := t.store.CountTaskJob(ctx, j.ID); err != nil {
			t.log.Error("task plate printed", "task", task, "plate", plate, "err", err)
		}
	}
	t.setBed(ctx, j.PrinterID, &printer.BedJob{JobID: j.ID, Name: j.Name, Result: "finished", Since: at})
	t.log.Info("print ended while the server was off: closed by the slicer's time", "printer", j.PrinterID,
		"job", j.ID, "ended", at.Local().Format("2006-01-02 15:04"))
	t.hub.Emit(printer.Event{PrinterID: j.PrinterID, Time: time.Now(), Kind: "print_end_estimated",
		Message: fmt.Sprintf("print %q ended while the farm server was off: finished at about %s by the slicer's time",
			j.Name, at.Local().Format("Jan 2 15:04")), Data: map[string]any{"job_id": j.ID}})
	// The videos and the print file are taken care of when the printer is
	// online (retryCleanups).
}

// correctEstimated sets the result a printer reports after coming back for
// its newest job when that was closed as finished by an estimate.
func (t *Tracker) correctEstimated(ctx context.Context, st printer.Status) {
	if st.State != printer.StateFailed {
		return // finished (or nothing to say): the estimate stands
	}
	j, err := t.store.LastJob(ctx, st.ID)
	if err != nil || j == nil || !j.EndEstimated || j.Result != "finished" || !sameJob(j, st) {
		return
	}
	result := "failed"
	if printer.Canceled(st) {
		result = "canceled"
	}
	if err := t.store.CorrectEstimatedEnd(ctx, j.ID, result); err != nil {
		t.log.Error("job result", "job", j.ID, "err", err)
		return
	}
	t.recordUsage(ctx, j.ID, result, st)
	why := ""
	if result == "failed" {
		why = printerReason(st)
		_ = t.store.SetJobPrinterReason(ctx, j.ID, why)
	}
	if b := st.BedJob; b != nil && b.JobID == j.ID {
		t.setBed(ctx, st.ID, &printer.BedJob{JobID: j.ID, Name: b.Name, Result: result, Since: b.Since, PrinterReason: why})
	}
	t.log.Info("printer reports the print closed by its estimate as not finished", "printer", st.ID, "job", j.ID, "result", result)
}
