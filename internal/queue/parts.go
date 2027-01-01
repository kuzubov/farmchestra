package queue

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/launch"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// partPlates adds the plates of a task that print only some things of another
// plate again (store.TaskPlate.Of) to the plates of every model: their times
// and weights are worked out from the whole plate's.
func (mf *modelFile) partPlates(t store.Task) {
	mf.plates = slices.Clone(mf.plates)
	for _, tp := range t.Plates {
		if tp.Of == 0 {
			continue
		}
		for _, pl := range mf.plates {
			if pl.Index != tp.Of {
				continue
			}
			pl.Index, pl.Pieces = tp.Plate, len(tp.Parts)
			pl.TimeS, pl.WeightG, pl.Changes = launch.PartTime(pl.TimeS, tp.Share), pl.WeightG*tp.Share, 0
			pl.Grams = slices.Clone(pl.Grams)
			for i := range pl.Grams {
				pl.Grams[i].UsedG *= tp.Share
			}
			mf.plates = append(mf.plates, pl)
			break
		}
	}
}

// partOptions tells the sender what of the plate to print.
func partOptions(opt *launch.Options, tp store.TaskPlate) {
	if tp.Of == 0 {
		return
	}
	opt.TaskPlate, opt.Share, opt.Only = tp.Plate, tp.Share, store.PartLabels(tp.Parts)
	for _, p := range tp.Parts {
		opt.Parts = append(opt.Parts, p.Key)
	}
}

// JobParts are the things on the plate of a finished print, to say which of
// them are bad.
type JobParts struct {
	// Can tells whether they can be marked one by one; Why not, for people.
	Can bool   `json:"can"`
	Why string `json:"why,omitempty"`
	// Reprint: the task of the print is still there, so that they can be
	// printed again by themselves.
	Reprint bool `json:"reprint"`
	// Replaced: the slicer project was replaced after the print, so the plate
	// of this number is another one now.
	Replaced  bool             `json:"replaced,omitempty"`
	Plate     int              `json:"plate"`
	PlateName string           `json:"plate_name,omitempty"`
	Bad       []store.BadParts `json:"bad,omitempty"` // marked before
	projects.PlateParts
}

// JobParts finds what was on the plate of a print.
func (q *Queue) JobParts(ctx context.Context, id int64) (*JobParts, error) {
	j, err := q.store.JobPlate(ctx, id)
	if err != nil {
		return nil, err
	}
	out := &JobParts{Plate: j.Plate, PlateParts: projects.PlateParts{Parts: []projects.PlatePart{}}}
	bad, err := q.store.JobBadParts(ctx, []int64{id})
	if err != nil {
		return nil, err
	}
	out.Bad = bad[id]
	switch {
	case j.Result != "finished":
		out.Why = "The print did not finish."
	case j.Pieces > 0:
		out.Why = "The products of a series are counted."
	case j.ProjectID == 0 || j.Plate == 0:
		out.Why = "The farm does not know what was on the plate: the print was not sent by the farm."
	}
	if out.Why != "" {
		return out, nil
	}
	p, err := q.store.GetProject(ctx, j.ProjectID)
	if errors.Is(err, store.ErrProjectNotFound) {
		out.Why = "The project of the print is deleted."
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := q.store.ProjectFiles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(files, func(f store.ProjectFile) bool { return f.ID == j.FileID })
	if i < 0 {
		out.Replaced = slices.ContainsFunc(files, func(f store.ProjectFile) bool {
			return f.Kind == projects.FileSlicer && projects.VariantOf(f.Path) == projects.VariantOf(j.Path)
		})
	}
	if out.Replaced = out.Replaced || j.Replaced; out.Replaced {
		out.Why = "The slicer project was replaced after this print: printed again, the plate would come from the new one."
		return out, nil
	}
	if i < 0 {
		out.Why = "The slicer project of the print is deleted."
		return out, nil
	}
	pp, err := q.projects.PartsOf(p, files[i], j.Plate)
	if err != nil {
		q.log.Warn("things on a plate", "job", id, "file", files[i].Path, "plate", j.Plate, "err", err)
		out.Why = "The farm could not read what is on the plate: " + err.Error()
		return out, nil
	}
	out.PlateParts = *pp
	out.PlateName = projects.PlateName(projects.MetaOf(files[i]), j.Plate)
	if len(j.Only) > 0 {
		only := map[string]bool{}
		for _, x := range j.Only {
			only[x.Key] = true
		}
		out.Parts = slices.DeleteFunc(out.Parts, func(x projects.PlatePart) bool { return !only[x.Key] })
	}
	if len(out.Parts) < 2 {
		out.Why = "There is one thing on the plate."
		return out, nil
	}
	out.Can = true
	if j.TaskID > 0 {
		if _, err := q.store.GetTask(ctx, j.TaskID); err == nil {
			out.Reprint = true
		} else if !errors.Is(err, store.ErrTaskNotFound) {
			return nil, err
		}
	}
	return out, nil
}

// MarkParts records that some things (keys) of a finished print are bad;
// reprint has the task print them again without the rest of the plate.
func (q *Queue) MarkParts(ctx context.Context, id int64, keys []string, reason string, reprint bool) (*store.BadParts, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return nil, fmt.Errorf("%w: say what is wrong", ErrInput)
	}
	jp, err := q.JobParts(ctx, id)
	if err != nil {
		return nil, err
	}
	if !jp.Can {
		return nil, fmt.Errorf("%w: %s", ErrInput, jp.Why)
	}
	if reprint && !jp.Reprint {
		return nil, fmt.Errorf("%w: the task of this print is deleted, so nothing can be printed again for it", ErrInput)
	}
	b := &store.BadParts{JobID: id, At: time.Now(), Reason: reason}
	marked := map[string]bool{}
	for _, m := range jp.Bad {
		for _, p := range m.Parts {
			marked[p.Key] = true
		}
	}
	found := map[string]bool{}
	fresh, share := 0, 0.0
	for _, p := range jp.Parts {
		if !slices.Contains(keys, p.Key) {
			continue
		}
		found[p.Key] = true
		if !marked[p.Key] {
			b.Parts = append(b.Parts, store.PartRef{Key: p.Key, Label: p.Label})
			share += p.Share
			fresh++
		}
	}
	for _, k := range keys {
		if !found[k] {
			return nil, fmt.Errorf("%w: the plate has no %q", ErrInput, k)
		}
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w: choose what is bad", ErrInput)
	}
	if len(found) == len(jp.Parts) {
		return nil, fmt.Errorf("%w: that is everything on the plate: mark the whole print bad", ErrInput)
	}
	if fresh == 0 {
		return nil, store.ErrPartsBad
	}
	b.Share = math.Round(share*10000) / 10000
	if err := q.store.MarkPartsBad(ctx, b, reprint); err != nil {
		return nil, err
	}
	j, _ := q.store.JobPlate(ctx, id)
	q.log.Info("things of a print marked bad", "job", id, "parts", store.PartLabels(b.Parts), "reason", reason, "task", j.TaskID, "task_plate", b.Plate)
	q.hub.Emit(printer.Event{PrinterID: j.PrinterID, Time: time.Now(), Kind: "print_rejected",
		Message: fmt.Sprintf("print %q: %s bad: %s", j.Name, store.PartLabels(b.Parts), reason),
		Data:    map[string]any{"job_id": id, "parts": b.Parts, "reprint": b.Plate > 0}})
	return b, nil
}

// UnmarkParts takes back a mark made by mistake.
func (q *Queue) UnmarkParts(ctx context.Context, id int64) error {
	b, err := q.store.UnmarkPartsBad(ctx, id)
	if err != nil {
		return err
	}
	j, _ := q.store.JobPlate(ctx, b.JobID)
	q.log.Info("bad mark of things taken back", "job", b.JobID, "parts", store.PartLabels(b.Parts))
	q.hub.Emit(printer.Event{PrinterID: j.PrinterID, Time: time.Now(), Kind: "print_unrejected",
		Message: fmt.Sprintf("print %q: %s good again (bad mark taken back)", j.Name, store.PartLabels(b.Parts)), Data: map[string]any{"job_id": b.JobID}})
	return nil
}

// TaskLabels lists the names of the things on every plate of a task.
func (q *Queue) TaskLabels(ctx context.Context, id int64) (map[int][]string, error) {
	t, err := q.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := q.store.GetProject(ctx, t.ProjectID)
	if err != nil {
		return nil, err
	}
	files, err := q.files(ctx, p)
	if err != nil {
		return nil, err
	}
	out := map[int][]string{}
	for _, f := range variantFiles(files, t.Variant) {
		l, err := q.projects.LabelsOf(p, f.ProjectFile)
		if err != nil {
			q.log.Warn("names on the plates", "task", id, "file", f.Path, "err", err)
			continue
		}
		out = l
		break
	}
	for _, tp := range t.Plates {
		if tp.Of > 0 {
			for _, x := range tp.Parts {
				out[tp.Plate] = append(out[tp.Plate], x.Label)
			}
		}
	}
	return out, nil
}
