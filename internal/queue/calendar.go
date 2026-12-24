package queue

import (
	"math"
	"sort"
	"time"
)

// Planning a serial plate by the hours of the farm. A print that ends when
// nobody is there blocks its printer until somebody comes, so the size of
// each print matters: a full plate for the night, a smaller one that ends
// before people leave. For every printer the plan works out, on a grid of
// time steps, the most pieces it can give by any time; the first time at
// which the printers together give enough is the end of the task.

// planStep is the grid of the plan in seconds.
const planStep = 300

// planDays are the horizons tried, in days.
var planDays = []int{3, 14, 60}

// tooLongQuiet is the note of a plan with a print longer than the time
// between the quiet hours.
const tooLongQuiet = "a print is longer than the time between the quiet hours"

// planOption is a print a printer can make of the plate.
type planOption struct {
	copies, pieces int // copies 0 = the plate as it is in the project
	dur            float64
}

// options are the prints of a plate on the printer, the largest first.
func (p planPrinter) options(plate int) []planOption {
	per := p.per[plate]
	if per <= 0 {
		return nil
	}
	if p.one == 0 {
		if p.times[plate] <= 0 {
			return nil
		}
		return []planOption{{pieces: per, dur: sendS + p.times[plate]*p.factor}}
	}
	var out []planOption
	for n := per / p.one; n >= 1; n-- {
		t := float64(p.layout.Time(n))
		if t <= 0 {
			return nil
		}
		out = append(out, planOption{copies: n, pieces: n * p.one, dur: sendS + t*p.factor})
	}
	return out
}

// planGrid is the time ahead in steps.
type planGrid struct {
	open  []bool // a person is there
	quiet []int  // steps until the quiet hours start
}

func newGrid(now time.Time, steps int, cal calendar) planGrid {
	g := planGrid{open: make([]bool, steps+1), quiet: make([]int, steps+1)}
	free := steps + 1 // nothing is known past the end
	for b := steps; b >= 0; b-- {
		t := now.Add(time.Duration(b*planStep) * time.Second)
		g.open[b] = cal.open(t).Equal(t)
		free++
		if cal.quiet != nil && (cal.quiet.In(t) || cal.quiet.In(t.Add((planStep-1)*time.Second))) {
			free = 0
		}
		g.quiet[b] = free
	}
	return g
}

// planLine is the best a printer can do: best[b] is the most pieces by step b
// (then the fewest prints), from[b] how it gets there.
type planLine struct {
	best []int64
	from []planMove
}

type planMove struct {
	prev, opt int // opt -1 = nothing started
}

const (
	pieceScore = 1_000_000 // a piece is worth more than any number of prints saved
	noScore    = math.MinInt64
)

func (g planGrid) line(opts []planOption, free float64, here bool) planLine {
	n := len(g.open)
	l := planLine{best: make([]int64, n), from: make([]planMove, n)}
	first := int(math.Ceil(free / planStep))
	for b := range l.best {
		l.best[b], l.from[b].opt = noScore, -1
	}
	for b := first; b < n; b++ {
		if b == first {
			l.best[b] = max(l.best[b], 0)
		} else if l.best[b-1] >= l.best[b] {
			l.best[b], l.from[b] = l.best[b-1], planMove{b - 1, -1}
		}
		if !g.open[b] && !(here && b == 0) {
			continue
		}
		for i, o := range opts {
			d := int(math.Ceil(o.dur / planStep))
			if e := b + d; e < n && d+int(spareTime/time.Second)/planStep <= g.quiet[b] {
				if v := l.best[b] + int64(o.pieces)*pieceScore - 1; v > l.best[e] {
					l.best[e], l.from[e] = v, planMove{b, i}
				}
			}
		}
	}
	return l
}

// pieces is what the printer gives by a step.
func (l planLine) pieces(b int) int {
	if l.best[b] <= 0 {
		return 0
	}
	return int((l.best[b] + pieceScore - 1) / pieceScore)
}

// prints are the options started to get there, in order.
func (l planLine) prints(b int) []int {
	var out []int
	if l.best[b] == noScore {
		return nil
	}
	for b > 0 {
		m := l.from[b]
		if m.opt >= 0 {
			out = append([]int{m.opt}, out...)
		} else if m.prev == 0 && l.best[b] == 0 {
			break
		}
		b = m.prev
	}
	return out
}

// calendarPlan splits the pieces left of one plate over the printers by the
// hours of the farm. With a due time that cannot be met, as many pieces as
// possible are ready by then, the rest as early as possible after it. nil =
// not done (nothing known about the plate, or it takes longer than the plan
// looks ahead).
func calendarPlan(ps []planPrinter, plate, need int, now time.Time, cal calendar, due time.Time) *Plan {
	opts := make([][]planOption, len(ps))
	free := make([]float64, len(ps))
	some := false
	for k, p := range ps {
		opts[k], free[k] = p.options(plate), p.free
		some = some || len(opts[k]) > 0
	}
	if !some || need <= 0 {
		return nil
	}
	plan := &Plan{Exact: true}
	for _, p := range ps {
		plan.Printers = append(plan.Printers, PlanPrinter{PrinterID: p.id, Label: p.label,
			Factor: math.Round(p.factor*1000) / 1000, FreeAt: now.Add(secs(p.free)), Plates: []PlanPlate{}})
	}
	// add starts what the lines give by the step.
	add := func(lines []planLine, at int) {
		for k, l := range lines {
			for _, i := range l.prints(at) {
				o := opts[k][i]
				plan.Printers[k].Plates = append(plan.Printers[k].Plates,
					PlanPlate{Plate: plate, StartAt: now, EndAt: now.Add(secs(o.dur)), Pieces: o.pieces, Copies: o.copies})
				need -= o.pieces
			}
		}
		plan.settle(cal, now)
	}
	for _, days := range planDays {
		steps := days * 24 * 3600 / planStep
		g := newGrid(now, steps, cal)
		solve := func() (lines []planLine, end int) {
			for k := range ps {
				lines = append(lines, g.line(opts[k], free[k], ps[k].free <= 0 && len(plan.Printers[k].Plates) == 0))
			}
			sum := func(b int) (n int) {
				for _, l := range lines {
					n += l.pieces(b)
				}
				return n
			}
			return lines, sort.Search(steps+1, func(b int) bool { return sum(b) >= need })
		}
		lines, end := solve()
		if end > steps {
			continue
		}
		if by := int(due.Sub(now).Seconds()) / planStep; !due.IsZero() && by > 0 && end > by {
			add(lines, by)
			for k, pp := range plan.Printers {
				if n := len(pp.Plates); n > 0 {
					free[k] = pp.Plates[n-1].EndAt.Sub(now).Seconds()
				}
			}
			if lines, end = solve(); end > steps {
				for k := range plan.Printers {
					for _, pl := range plan.Printers[k].Plates {
						need += pl.Pieces
					}
					plan.Printers[k].Plates, free[k] = []PlanPlate{}, ps[k].free
				}
				continue
			}
		}
		add(lines, end)
		plan.lessen(ps, -need)
		plan.settle(cal, now)
		return plan
	}
	return nil
}

func secs(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// lessen takes the pieces nobody needs off the prints that start last.
func (plan *Plan) lessen(ps []planPrinter, over int) {
	type at struct{ k, i int }
	var all []at
	for k := range plan.Printers {
		for i := range plan.Printers[k].Plates {
			all = append(all, at{k, i})
		}
	}
	get := func(a at) *PlanPlate { return &plan.Printers[a.k].Plates[a.i] }
	sort.SliceStable(all, func(i, j int) bool { return get(all[i]).StartAt.After(get(all[j]).StartAt) })
	for _, a := range all {
		pl, p := get(a), ps[a.k]
		if pl.Pieces <= over {
			over -= pl.Pieces
			pl.Pieces = 0
		} else if p.one > 0 && over >= p.one {
			off := over / p.one
			over -= off * p.one
			pl.Copies -= off
			pl.Pieces -= off * p.one
			pl.EndAt = pl.StartAt.Add(secs(sendS + float64(p.layout.Time(pl.Copies))*p.factor))
		}
	}
	for k := range plan.Printers {
		kept := []PlanPlate{}
		for _, pl := range plan.Printers[k].Plates {
			if pl.Pieces > 0 {
				kept = append(kept, pl)
			}
		}
		plan.Printers[k].Plates = kept
	}
}

// settle moves every print of the plan to the first time it may start after
// the one before. A printer free now can be started now, whatever the hours:
// a person is looking at the plan.
func (plan *Plan) settle(cal calendar, now time.Time) {
	plan.DoneAt, plan.Note = time.Time{}, ""
	for k := range plan.Printers {
		pp := &plan.Printers[k]
		t := pp.FreeAt
		for i := range pp.Plates {
			pl := &pp.Plates[i]
			dur := pl.EndAt.Sub(pl.StartAt)
			at, ok := cal.start(t, dur, i == 0 && !t.After(now))
			if !ok {
				at, plan.Note = t, tooLongQuiet
			}
			pl.StartAt, pl.EndAt = at, at.Add(dur)
			t = pl.EndAt
			if t.After(plan.DoneAt) {
				plan.DoneAt = t
			}
		}
	}
}

// planSerial plans the pieces left of a serial task.
func planSerial(ps []planPrinter, left map[int]int, now time.Time, cal calendar, due time.Time) *Plan {
	if cal.set() || !due.IsZero() {
		plate, plates := 0, 0
		for pl, n := range left {
			if n > 0 {
				plate = pl
				plates++
			}
		}
		if plates == 1 {
			if plan := calendarPlan(ps, plate, left[plate], now, cal, due); plan != nil {
				return plan
			}
		}
	}
	plan := serialPlan(ps, left, now)
	if plan != nil && cal.set() {
		plan.settle(cal, now)
	}
	return plan
}

// runningPrint is a print of a task on a printer now.
type runningPrint struct {
	plate, pieces int
	ends          time.Time
}

// readyBy is how many finished products a task has by a time: the good ones,
// the running prints and the planned ones that end by then, all counted good.
func (s *taskState) readyBy(plan *Plan, running []runningPrint, due time.Time) int {
	by := map[int]int{}
	for _, r := range running {
		if !r.ends.After(due) {
			by[r.plate] += r.pieces
		}
	}
	if plan != nil {
		for _, pp := range plan.Printers {
			for _, pl := range pp.Plates {
				if !pl.EndAt.After(due) {
					by[pl.Plate] += pl.Pieces
				}
			}
		}
	}
	ready := math.MaxInt
	for _, tp := range s.view.Task.Plates {
		ready = min(ready, tp.Copies, tp.Done+by[tp.Plate])
	}
	if ready == math.MaxInt {
		return 0
	}
	return ready
}
