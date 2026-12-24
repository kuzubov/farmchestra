package queue

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Mixed tasks print several kinds of product on one plate. The farm makes one
// slicer project of them (projects.CreateMix); a full plate holds whole sets
// with the shares of the amounts asked for, and a print takes of each kind
// only what is still missing.

// mixSets is how many sets a mixed task may put on a plate: as many as fit.
const mixSets = 1000

func sum(l []int) int {
	n := 0
	for _, x := range l {
		n += x
	}
	return n
}

// mixCounts are the products of every kind for a print of at most the given
// sets when left of each are still to be started.
func mixCounts(mix *projects.Mix, left []int, sets int) []int {
	out := mix.Counts(max(1, sets))
	for i := range out {
		if i < len(left) {
			out[i] = min(out[i], left[i])
		} else {
			out[i] = 0
		}
	}
	return out
}

// mixShare is about how much of the time and filament of the given sets a
// print with these products of every kind takes: by the grams of the kinds.
func mixShare(mix *projects.Mix, counts []int, sets int) float64 {
	grams := func(counts []int) float64 {
		g := 0.0
		for _, x := range mix.Uses(counts) {
			g += x
		}
		return g
	}
	full := mix.Counts(max(1, sets))
	if all := grams(full); all > 0 {
		return min(1, grams(counts)/all)
	}
	if n := sum(full); n > 0 {
		return min(1, float64(sum(counts))/float64(n))
	}
	return 1
}

// setsLeft is how many sets it takes to start all that is left of every kind.
func (s *taskState) setsLeft() int {
	for _, mf := range s.models {
		if mf.mix == nil {
			continue
		}
		n := 0
		for i, k := range mf.mix.Kinds {
			if i < len(s.kinds) {
				n = max(n, (s.kinds[i]+k.Each-1)/k.Each)
			}
		}
		return n
	}
	return 0
}

// mixPlan turns the plan of a mixed task from sets into the pieces every
// print will give: what is left when it starts. A print without some of the
// kinds ends earlier.
func (s *taskState) mixPlan(plan *Plan) {
	if plan == nil || len(s.kinds) == 0 {
		return
	}
	var mix *projects.Mix
	for _, mf := range s.models {
		if mf.mix != nil {
			mix = mf.mix
			break
		}
	}
	if mix == nil {
		return
	}
	var all []*PlanPlate
	for i := range plan.Printers {
		for j := range plan.Printers[i].Plates {
			all = append(all, &plan.Printers[i].Plates[j])
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].StartAt.Before(all[j].StartAt) })
	left := slices.Clone(s.kinds)
	for _, pl := range all {
		counts := mixCounts(mix, left, pl.Pieces)
		for i, n := range counts {
			left[i] -= n
		}
		dur := pl.EndAt.Sub(pl.StartAt)
		if send := sendS * time.Second; dur > send {
			dur = send + time.Duration(float64(dur-send)*mixShare(mix, counts, pl.Pieces))
		}
		pl.EndAt = pl.StartAt.Add(dur)
		pl.Pieces = sum(counts)
	}
	plan.DoneAt = time.Time{}
	for i := range plan.Printers {
		pls := plan.Printers[i].Plates
		for j := range pls {
			if j > 0 { // right after the print before
				dur := pls[j].EndAt.Sub(pls[j].StartAt)
				pls[j].StartAt = pls[j-1].EndAt
				pls[j].EndAt = pls[j].StartAt.Add(dur)
			}
			if pls[j].EndAt.After(plan.DoneAt) {
				plan.DoneAt = pls[j].EndAt
			}
		}
	}
}

// mixRow is a row of a mixed series while it is made.
type mixRow struct {
	in      TaskInput
	part    projects.MixPart
	colours []string
	allowed []string // printers (ids) the product may go to
}

// createMixed adds a series whose rows share plates.
func (q *Queue) createMixed(ctx context.Context, sr *store.Series, in SeriesInput) ([]*store.Task, error) {
	var rows []mixRow
	for i, row := range in.Rows {
		if row.Pieces < 1 {
			return nil, fmt.Errorf("%w: row %d: pieces must be 1 to %d", ErrInput, i+1, maxPieces)
		}
		if validColors(row.Colors) != validColors(in.Rows[0].Colors) {
			return nil, fmt.Errorf("%w: products on one plate need the same filament rule", ErrInput)
		}
		for _, m := range row.PerPlate {
			for _, n := range m {
				if n != 1 {
					return nil, fmt.Errorf("%w: row %d: the project must hold one product to share a plate with others", ErrInput, i+1)
				}
			}
		}
		_, p, err := q.newTask(ctx, row) // checks the row
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		files, err := q.files(ctx, p)
		if err != nil {
			return nil, err
		}
		r := mixRow{in: row, part: projects.MixPart{Name: p.Name, Files: variantFiles(files, row.Variant), Amount: row.Pieces}}
		if row.Variant != "" {
			r.part.Name += " / " + row.Variant
		}
		for _, f := range metaOf(r.part.Files[0]).Filaments {
			if c := f.Type + " " + strings.ToUpper(f.Color); !slices.Contains(r.colours, c) {
				r.colours = append(r.colours, c)
			}
		}
		targets, err := q.projects.Targets(ctx, p, nil)
		if err != nil {
			return nil, err
		}
		for _, tg := range targets {
			if len(in.OnlyPrinters) == 0 || slices.Contains(in.OnlyPrinters, tg.PrinterID) {
				r.allowed = append(r.allowed, tg.PrinterID)
			}
		}
		rows = append(rows, r)
	}

	// Rows share a plate while the slots of a printer hold their colours.
	most, printers := 0, q.hub.Snapshot()
	if validColors(in.Rows[0].Colors) != store.ColorsOne {
		for _, st := range printers {
			if len(in.OnlyPrinters) > 0 && !slices.Contains(in.OnlyPrinters, st.ID) {
				continue
			}
			n := 0
			for _, t := range st.Trays {
				if t.Unit >= 0 {
					n++
				}
			}
			most = max(most, n)
		}
	}
	var tasks []*store.Task
	made := []int64{}
	fail := func(err error) ([]*store.Task, error) {
		q.dropMixes(context.WithoutCancel(ctx), made)
		return nil, err
	}
	for _, g := range mixGroups(rows, most) {
		if len(g) == 1 {
			g[0].in.Name, g[0].in.Notes = "", ""
			if g[0].in.AutoCopies == 0 {
				g[0].in.AutoCopies = mixSets
			}
			t, p, err := q.newTask(ctx, g[0].in)
			if err != nil {
				return fail(err)
			}
			t.OnlyPrinters = in.OnlyPrinters
			if sr.Name == "" {
				sr.Name = p.Name
			}
			tasks = append(tasks, t)
			continue
		}
		allowed := g[0].allowed
		var names []string
		var parts []projects.MixPart
		var kinds []store.TaskKind
		pieces := 0
		for _, r := range g {
			allowed = slices.DeleteFunc(slices.Clone(allowed), func(id string) bool { return !slices.Contains(r.allowed, id) })
			names, parts = append(names, r.part.Name), append(parts, r.part)
			kinds = append(kinds, store.TaskKind{Name: r.part.Name, ProjectID: r.in.ProjectID, Variant: r.in.Variant,
				Pieces: r.in.Pieces, Spare: r.in.Spare})
			pieces += r.in.Pieces
		}
		if len(allowed) == 0 {
			return fail(fmt.Errorf("%w: no printer may print all of %s", ErrInput, strings.Join(names, ", ")))
		}
		name := strings.Join(names, " + ")
		if r := []rune(name); len(r) > 50 {
			name = strings.TrimSpace(string(r[:50])) + "..."
		}
		p, err := q.projects.CreateMix(ctx, name, parts)
		if err != nil {
			return fail(err)
		}
		made = append(made, p.ID)
		t, _, err := q.newTask(ctx, TaskInput{ProjectID: p.ID, Pieces: pieces, Colors: g[0].in.Colors, AutoCopies: mixSets})
		if err != nil {
			return fail(err)
		}
		t.Kinds, t.OnlyPrinters = kinds, in.OnlyPrinters
		if len(allowed) < len(printers) { // one of the products may not go everywhere
			t.OnlyPrinters = allowed
		}
		if sr.Name == "" {
			sr.Name = name
		}
		tasks = append(tasks, t)
	}
	if err := q.store.CreateSeries(ctx, sr, tasks); err != nil {
		return fail(err)
	}
	q.log.Info("mixed series added", "series", sr.ID, "name", sr.Name, "rows", len(rows), "tasks", len(tasks))
	return tasks, nil
}

// mixGroups puts the rows together in their order as long as the colours of a
// group fit into most slots (0 = no limit).
func mixGroups(rows []mixRow, most int) [][]mixRow {
	var out [][]mixRow
	var have [][]string
next:
	for _, r := range rows {
		for g := range out {
			all := slices.Clone(have[g])
			for _, c := range r.colours {
				if !slices.Contains(all, c) {
					all = append(all, c)
				}
			}
			if most == 0 || len(all) <= most {
				out[g], have[g] = append(out[g], r), all
				continue next
			}
		}
		out, have = append(out, []mixRow{r}), append(have, r.colours)
	}
	return out
}

// unusedMixes are the projects the farm made for the mixed tasks that no
// print was ever started from.
func (q *Queue) unusedMixes(ctx context.Context, tasks []int64) []int64 {
	var out []int64
	for _, id := range tasks {
		t, err := q.store.GetTask(ctx, id)
		if err != nil || len(t.Kinds) == 0 {
			continue
		}
		if had, err := q.store.TaskHasJob(ctx, id); err == nil && !had {
			out = append(out, t.ProjectID)
		}
	}
	return out
}

// dropMixes removes projects the farm made for mixed tasks.
func (q *Queue) dropMixes(ctx context.Context, ids []int64) {
	for _, id := range ids {
		if err := q.projects.Delete(ctx, id, store.DeletedByHand); err != nil {
			q.log.Warn("mixed project not removed", "project", id, "err", err)
		}
	}
}
