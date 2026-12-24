package queue

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Serial tasks ask for a number of good pieces instead of prints. One print
// of a plate gives several pieces, not the same number on every printer
// model (each may have its own slicer project), and some come out bad: the
// person who clears the bed says how many are good, and the queue goes on
// until enough are. The last print may give more than is missing.

// maxPieces is the most pieces a task or a plate may have.
const maxPieces = 10000

// checkPerPlate checks the pieces per plate a person gave.
func checkPerPlate(per map[int]map[string]int) error {
	for plate, m := range per {
		for model, n := range m {
			if n < 1 || n > maxPieces {
				return fmt.Errorf("%w: pieces on plate %d (%s) must be 1 to %d", ErrInput, plate, model, maxPieces)
			}
		}
	}
	return nil
}

func taskPlate(t store.Task, plate int) store.TaskPlate {
	for _, p := range t.Plates {
		if p.Plate == plate {
			return p
		}
	}
	return store.TaskPlate{Plate: plate}
}

// piecesOf is how many pieces one print of a task plate gives with a slicer
// project: what the person said for the project's printer model (a switched
// project keeps its layout), else the objects on the plate, at least 1.
//
// A task laid out by the farm has several copies of the project on the plate.
func piecesOf(mf modelFile, tp store.TaskPlate) int { return piecesOfOne(mf, tp) * max(1, mf.copies) }

func piecesOfOne(mf modelFile, tp store.TaskPlate) int {
	if mf.mix != nil {
		return 1 // counted in sets
	}
	own := projects.PrinterModel(mf.file.ProjectFile)
	for model, n := range tp.PerPlate {
		if n > 0 && projects.SameModel(model, own) {
			return n
		}
	}
	for _, pl := range mf.plates {
		if pl.Index == tp.Plate && pl.Pieces > 0 {
			return pl.Pieces
		}
	}
	return 1
}

// piecesLeft is how many pieces of a serial plate are still to be started:
// what is missing, with the spare (percent expected bad) on top.
func piecesLeft(copies, done, printing, spare int) int {
	missing := copies - done
	if missing <= 0 {
		return 0
	}
	if spare > 0 {
		missing = (missing*100 + 99 - spare) / (100 - spare) // rounded up
	}
	return max(0, missing-printing)
}

// extra sets how many pieces more than asked each plate gives in the end.
func (s *taskState) extra(plan *Plan) {
	planned := map[int]int{}
	if plan != nil {
		for _, pp := range plan.Printers {
			for _, pl := range pp.Plates {
				planned[pl.Plate] += pl.Pieces
			}
		}
	}
	for i := range s.view.Plates {
		p := &s.view.Plates[i]
		p.Extra = max(0, p.Done+p.Printing+planned[p.Plate]-p.Copies)
	}
}

// serialPlan splits the pieces left (plate -> pieces) over the printers. With
// one plate the split is the best one: the earliest time by which the
// printers together give enough pieces, without prints that are not needed.
// Several plates are handed out one print at a time, the plate with the most
// work left first, to the printer that ends it first.
func serialPlan(ps []planPrinter, left map[int]int, now time.Time) *Plan {
	if len(ps) == 0 {
		return nil
	}
	plan := &Plan{Exact: true}
	longest := map[int]float64{}
	var plates []int
	for pl, n := range left {
		if n <= 0 {
			continue
		}
		for _, p := range ps {
			if p.per[pl] > 0 {
				longest[pl] = math.Max(longest[pl], p.times[pl])
			}
		}
		if longest[pl] == 0 {
			plan.Unknown = append(plan.Unknown, pl)
			continue
		}
		plates = append(plates, pl)
	}
	sort.Ints(plan.Unknown)
	sort.Ints(plates)
	if len(plates) == 0 {
		return nil
	}
	// dur is how long a print of the plate keeps the printer busy (infinite
	// when its project has no such plate).
	dur := func(p planPrinter, pl int) float64 {
		if p.per[pl] <= 0 {
			return math.Inf(1)
		}
		t := p.times[pl]
		if t == 0 {
			t = longest[pl]
		}
		return sendS + t*p.factor
	}
	prints := make([][]int, len(ps)) // the plates of each printer, in order
	if len(plates) == 1 {
		pl := plates[0]
		for k, n := range splitPieces(ps, pl, left[pl], dur) {
			for range n {
				prints[k] = append(prints[k], pl)
			}
		}
	} else {
		plan.Exact = false
		rest := map[int]int{}
		most := map[int]int{}
		load := make([]float64, len(ps))
		for k, p := range ps {
			load[k] = p.free
			for _, pl := range plates {
				rest[pl], most[pl] = left[pl], max(most[pl], p.per[pl])
			}
		}
		for {
			best, work := 0, 0.0
			for _, pl := range plates {
				if w := math.Ceil(float64(rest[pl])/float64(most[pl])) * longest[pl]; rest[pl] > 0 && w > work {
					best, work = pl, w
				}
			}
			if best == 0 {
				break
			}
			k := 0
			for j := range ps {
				if load[j]+dur(ps[j], best) < load[k]+dur(ps[k], best) {
					k = j
				}
			}
			load[k] += dur(ps[k], best)
			rest[best] -= ps[k].per[best]
			prints[k] = append(prints[k], best)
		}
	}
	at := func(s float64) time.Time { return now.Add(time.Duration(s) * time.Second) }
	for k, p := range ps {
		pp := PlanPrinter{PrinterID: p.id, Label: p.label, Factor: math.Round(p.factor*1000) / 1000,
			FreeAt: at(p.free), Plates: []PlanPlate{}}
		t := p.free
		for _, pl := range prints[k] {
			end := t + dur(p, pl)
			pp.Plates = append(pp.Plates, PlanPlate{Plate: pl, StartAt: at(t), EndAt: at(end), Pieces: p.per[pl]})
			t = end
		}
		if len(prints[k]) > 0 && at(t).After(plan.DoneAt) {
			plan.DoneAt = at(t)
		}
		plan.Printers = append(plan.Printers, pp)
	}
	if len(plates) == 1 {
		plan.trim(ps, left[plates[0]])
	}
	return plan
}

// trim takes the copies nobody needs off the print that starts last: every
// start puts a full plate on, or only what is still missing.
func (plan *Plan) trim(ps []planPrinter, need int) {
	var last *PlanPlate
	var on planPrinter
	pieces := 0
	for k := range plan.Printers {
		for i := range plan.Printers[k].Plates {
			pl := &plan.Printers[k].Plates[i]
			pieces += pl.Pieces
			if last == nil || pl.StartAt.After(last.StartAt) || (pl.StartAt.Equal(last.StartAt) && pl.EndAt.After(last.EndAt)) {
				last, on = pl, ps[k]
			}
		}
	}
	if last == nil || on.one == 0 {
		return
	}
	off := min((pieces-need)/on.one, last.Pieces/on.one-1)
	if off <= 0 {
		return
	}
	last.Pieces -= off * on.one
	last.EndAt = last.StartAt.Add(time.Duration(sendS+float64(on.layout.Time(last.Pieces/on.one))*on.factor) * time.Second)
	plan.DoneAt = time.Time{}
	for _, pp := range plan.Printers {
		if n := len(pp.Plates); n > 0 && pp.Plates[n-1].EndAt.After(plan.DoneAt) {
			plan.DoneAt = pp.Plates[n-1].EndAt
		}
	}
}

// splitPieces is how many prints of a plate each printer makes so that need
// pieces are done as early as possible.
func splitPieces(ps []planPrinter, plate, need int, dur func(planPrinter, int) float64) []int {
	prints := make([]int, len(ps))
	// by counts the prints each printer ends by a time, and the pieces.
	by := func(end float64) int {
		pieces := 0
		for k, p := range ps {
			prints[k] = 0
			if d := dur(p, plate); !math.IsInf(d, 1) && end > p.free {
				prints[k] = int((end - p.free + 1e-6) / d)
			}
			pieces += prints[k] * p.per[plate]
		}
		return pieces
	}
	lo, hi := 0.0, math.Inf(1)
	for _, p := range ps {
		if n := p.per[plate]; n > 0 {
			hi = math.Min(hi, p.free+dur(p, plate)*math.Ceil(float64(need)/float64(n)))
		}
	}
	for hi-lo > 0.5 {
		if mid := (lo + hi) / 2; by(mid) >= need {
			hi = mid
		} else {
			lo = mid
		}
	}
	over := by(hi) - need
	// Drop the prints not needed, the ones that end last first.
	for {
		drop := -1
		last := 0.0
		for k, p := range ps {
			if prints[k] == 0 || p.per[plate] > over {
				continue
			}
			if end := p.free + float64(prints[k])*dur(p, plate); end > last {
				drop, last = k, end
			}
		}
		if drop < 0 {
			return prints
		}
		prints[drop]--
		over -= ps[drop].per[plate]
	}
}
