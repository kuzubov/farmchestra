package queue

import (
	"context"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Serial tasks can be laid out by the farm (store.Task.AutoCopies): the
// project holds one product, and the farm puts as many copies on each
// printer's plate as asked and as fit there. The forecast compares the
// choices before the series is made: a full plate needs fewer starts, small
// plates spread over the printers end earlier.

// maxSpare is the most percent of bad pieces a task may plan for.
const maxSpare = 50

// layOut puts at most want copies on the plate of the model.
func (mf *modelFile) layOut(l projects.Layout, want int) {
	if mf.problem != "" {
		return
	}
	switch l.State {
	case "done":
	case "cannot":
		if mf.mix != nil {
			mf.problem = "the farm cannot lay out the kinds on the plate of " + mf.model + ": " + l.Error
		}
		return // its own layout, one copy
	default:
		mf.problem = "the farm is working out how many copies fit on the plate of " + mf.model + ": wait a moment"
		return
	}
	mf.copies = min(want, l.Max)
	if mf.copies < 2 && mf.mix == nil {
		return
	}
	mf.copies, mf.layout = max(1, mf.copies), l
	mf.plates = slices.Clone(mf.plates)
	for i := range mf.plates {
		p := &mf.plates[i]
		more := 1.0
		if l.WeightG1 > 0 {
			more = l.Weight(mf.copies) / l.WeightG1
		}
		p.TimeS, p.WeightG, p.Changes = l.Time(mf.copies), l.Weight(mf.copies), 0
		p.Grams = slices.Clone(p.Grams)
		for j := range p.Grams {
			p.Grams[j].UsedG *= more
		}
	}
}

// copiesFor is how many copies the next print of a plate gets when left
// pieces are still to be started: a full plate, or only what is missing.
// (0 = the project's own layout.)
func (mf modelFile) copiesFor(tp store.TaskPlate, left int) int {
	if mf.copies < 2 {
		return mf.copies
	}
	one := piecesOfOne(mf, tp)
	return max(1, min(mf.copies, (left+one-1)/one))
}

// ForecastInput is a row of a series before it is made.
type ForecastInput struct {
	ProjectID    int64                  `json:"project_id"`
	Variant      string                 `json:"variant"`
	Pieces       int                    `json:"pieces"`
	PerPlate     map[int]map[string]int `json:"per_plate,omitempty"`
	Spare        int                    `json:"spare,omitempty"`
	OnlyPrinters []string               `json:"only_printers,omitempty"`
	// DueAt and Quiet: see store.Task.
	DueAt time.Time `json:"due_at,omitzero"`
	Quiet bool      `json:"quiet,omitempty"`
	// Before are the rows of the same series that come before this one, each
	// with the Copies chosen for it (0 = its plate as it is).
	Before []ForecastInput `json:"before,omitempty"`
	Copies int             `json:"copies,omitempty"`
}

// Forecast is what the farm can lay out and how long it takes.
type Forecast struct {
	// State: working (ask again), done, or cannot (Error says why).
	State  string          `json:"state"`
	Error  string          `json:"error,omitempty"`
	Models []ForecastModel `json:"models"`
	// Options are the choices, fewest copies first.
	Options []ForecastOption `json:"options"`
	// Printers are the printers counted; Offline the ones left out because
	// they are not connected (chosen printers always count).
	Printers []string `json:"printers"`
	Offline  []string `json:"offline"`
	// Busy are the printers with other work planned before this row: plates of
	// the tasks in the queue and of the rows before.
	Busy []ForecastBusy `json:"busy"`
}

// ForecastBusy is until when a printer has other work.
type ForecastBusy struct {
	Label string    `json:"label"`
	Until time.Time `json:"until"`
}

// ForecastModel is how many copies fit on the plate of a printer model.
type ForecastModel struct {
	Model string `json:"model"`
	State string `json:"state"`
	Max   int    `json:"max,omitempty"`
	Error string `json:"error,omitempty"`
}

// ForecastOption is the row printed with at most Copies copies on a plate.
type ForecastOption struct {
	Copies int       `json:"copies"`
	DoneAt time.Time `json:"done_at"`
	TimeS  int       `json:"time_s"` // from now to DoneAt
	// FirstAt is when it would be done if the series were the first in the
	// queue (zero = no earlier).
	FirstAt time.Time `json:"first_at,omitzero"`
	Prints  int       `json:"prints"` // plates to start
	Pieces  int       `json:"pieces"` // they give, all good
	// LongestS is the longest single print.
	LongestS int `json:"longest_s"`
	// ByDue is how many pieces are ready by the due time (with one ahead).
	ByDue    *int           `json:"by_due,omitempty"`
	Printers []ForecastPart `json:"printers"`
}

// ForecastPart is what one printer makes: the pieces of each of its prints.
type ForecastPart struct {
	Label  string `json:"label"`
	Prints []int  `json:"prints"`
}

// forecastEarlier is the least gain worth telling of a row put first.
const forecastEarlier = 5 * time.Minute

// Forecast compares the layouts of a row on the printers it may go to, after
// what they print now and what the tasks in the queue will put on them.
func (q *Queue) Forecast(ctx context.Context, in ForecastInput) (*Forecast, error) {
	t, p, err := q.newTask(ctx, TaskInput{ProjectID: in.ProjectID, Variant: in.Variant, Pieces: in.Pieces, PerPlate: in.PerPlate,
		Spare: in.Spare})
	if err != nil {
		return nil, err
	}
	t.OnlyPrinters = in.OnlyPrinters
	out := &Forecast{State: "done", Models: []ForecastModel{}, Options: []ForecastOption{}, Printers: []string{}, Offline: []string{}, Busy: []ForecastBusy{}}
	s, err := q.taskState(ctx, *t, nil)
	if err != nil {
		return nil, err
	}

	// The printers: chosen ones count even when off now; else the connected
	// ones, or all when none is.
	all := q.hub.Snapshot()
	sort.Slice(all, func(i, j int) bool { return lessLabel(all[i].Label, all[j].Label) })
	online := 0
	for _, c := range q.candidates(s, all, nil) {
		if c.State != "offline" && !c.CannotPrint {
			online++
		}
	}
	var printers []printer.Status
	for _, st := range all {
		if !st.Online && s.allowed[st.ID] {
			if len(in.OnlyPrinters) == 0 && online > 0 {
				out.Offline = append(out.Offline, st.Label)
				continue
			}
			st.Online, st.State = true, printer.StateIdle
		}
		printers = append(printers, st)
	}
	cands := q.candidates(s, printers, nil)

	layouts := map[string]projects.Layout{}
	most := 0
	for _, c := range cands {
		if _, seen := layouts[c.Model]; seen || c.CannotPrint {
			continue
		}
		mf, _ := fileFor(s.models, c.Model)
		l := q.projects.Layout(p, mf.file.ProjectFile, mf.model)
		layouts[c.Model] = l
		out.Models = append(out.Models, ForecastModel{Model: c.Model, State: l.State, Max: l.Max, Error: l.Error})
		switch l.State {
		case "done":
			most = max(most, l.Max)
		case "cannot":
			most = max(most, 1)
		default:
			out.State = "working"
		}
	}
	if len(cands) == 0 || len(out.Models) == 0 {
		out.State, out.Error = "cannot", "no printer of the farm can print this product now"
		return out, nil
	}
	if out.State == "working" {
		return out, nil
	}
	if most == 1 {
		for _, m := range out.Models {
			if m.State == "cannot" {
				out.State, out.Error = "cannot", m.Error
			}
		}
	}

	paces, err := q.store.PrinterPaces(ctx)
	if err != nil {
		q.log.Warn("printer paces", "err", err)
	}
	now := time.Now()
	cal := q.Hours(ctx).calendar(in.Quiet)
	due := in.DueAt
	if !due.After(now) {
		due = time.Time{}
	}
	_, queued, err := q.overview(ctx)
	if err != nil {
		return nil, err
	}
	first := map[string]time.Time{} // as if nothing waited in the queue
	for i, b := range in.Before {
		if i == maxRows {
			break
		}
		bt, _, err := q.newTask(ctx, TaskInput{ProjectID: b.ProjectID, Variant: b.Variant, Pieces: b.Pieces, PerPlate: b.PerPlate,
			Spare: b.Spare, AutoCopies: b.Copies})
		if err != nil {
			continue // the row is not filled in yet
		}
		bt.OnlyPrinters = in.OnlyPrinters
		bs, err := q.taskState(ctx, *bt, nil)
		if err != nil {
			return nil, err
		}
		bc := q.candidates(bs, printers, nil)
		for _, after := range []map[string]time.Time{queued, first} {
			planSerial(planInput(bs, bc, printers, paces, nil, after, now), bs.left, now, cal, due).keepBusy(after)
		}
	}
	own := s.models
	for _, n := range layoutChoices(most) {
		s.models = slices.Clone(own)
		for i := range s.models {
			for model, l := range layouts {
				if projects.SameModel(model, s.models[i].model) {
					s.models[i].layOut(l, n)
				}
			}
		}
		plan := planSerial(planInput(s, cands, printers, paces, nil, queued, now), s.left, now, cal, due)
		if plan == nil || len(plan.Unknown) > 0 || plan.Note != "" {
			continue
		}
		o := ForecastOption{Copies: n, DoneAt: plan.DoneAt, TimeS: int(plan.DoneAt.Sub(now).Seconds()), Printers: []ForecastPart{}}
		if alone := planSerial(planInput(s, cands, printers, paces, nil, first, now), s.left, now, cal, due); alone != nil &&
			alone.Note == "" && alone.DoneAt.Add(forecastEarlier).Before(plan.DoneAt) {
			o.FirstAt = alone.DoneAt
		}
		if !due.IsZero() {
			n := s.readyBy(plan, nil, due)
			o.ByDue = &n
		}
		for _, pp := range plan.Printers {
			if len(pp.Plates) == 0 {
				continue
			}
			part := ForecastPart{Label: pp.Label}
			o.Prints += len(pp.Plates)
			for _, pl := range pp.Plates {
				o.Pieces += pl.Pieces
				part.Prints = append(part.Prints, pl.Pieces)
				o.LongestS = max(o.LongestS, int(math.Round(pl.EndAt.Sub(pl.StartAt).Seconds()))-sendS)
			}
			o.Printers = append(o.Printers, part)
		}
		sort.Slice(o.Printers, func(i, j int) bool { return lessLabel(o.Printers[i].Label, o.Printers[j].Label) })
		out.Options = append(out.Options, o)
	}
	if len(out.Options) == 0 && cal.quiet != nil {
		out.State, out.Error = "cannot", tooLongQuiet
	}
	for _, c := range cands {
		if c.CannotPrint {
			continue
		}
		out.Printers = append(out.Printers, c.Label)
		if t, ok := queued[c.PrinterID]; ok && t.After(now) {
			out.Busy = append(out.Busy, ForecastBusy{Label: c.Label, Until: t})
		}
	}
	sort.Slice(out.Busy, func(i, j int) bool { return lessLabel(out.Busy[i].Label, out.Busy[j].Label) })
	sort.Slice(out.Printers, func(i, j int) bool { return lessLabel(out.Printers[i], out.Printers[j]) })
	return out, nil
}

// layoutChoices are the numbers of copies worth comparing: every one up to 6,
// else doubling ones, with the full plate.
func layoutChoices(most int) []int {
	var out []int
	for n := 1; n < most; {
		out = append(out, n)
		if most <= 6 {
			n++
		} else {
			n *= 2
		}
	}
	return append(out, max(1, most))
}
