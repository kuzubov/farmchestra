package queue

import (
	"math"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// The plan of a task: which of its plates left each printer should print, so
// that the whole task is done as early as possible (the printers differ in
// speed, the plates in length). Times are the slicer's estimate for the
// printer's model times the printer's own pace, plus the time to slice and
// send. The person still starts every plate; the plan only proposes, and it
// is made again on every look, from what the printers report now.

// sendS is the time from "Start" to the print's start: slicing and upload.
const sendS = 180

// planNodes bounds the exact search; past it the best split found is kept.
const planNodes = 300_000

// Plan is the proposed split of a task's plates left over its printers.
type Plan struct {
	DoneAt time.Time `json:"done_at"` // the task's last plate ends
	// InOrderAt is when it would end with the plates started in number order
	// by whichever printer gets free first (zero when the same).
	InOrderAt time.Time     `json:"in_order_at,omitzero"`
	Exact     bool          `json:"exact"` // the best split (not only a good one)
	Printers  []PlanPrinter `json:"printers"`
	// Unknown are plates with no time on any printer yet (not sliced): left
	// out of the plan.
	Unknown []int `json:"unknown,omitempty"`
	// Note is what the plan could not keep to.
	Note string `json:"note,omitempty"`
}

// PlanDue is how many finished products of a task are ready by its due time,
// of how many. First is how many would be if the task were the first of the
// queue (only when that is more).
type PlanDue struct {
	Ready int `json:"ready"`
	Of    int `json:"of"`
	First int `json:"first,omitempty"`
}

// PlanPrinter is one printer in a plan.
type PlanPrinter struct {
	PrinterID string      `json:"printer_id"`
	Label     string      `json:"label"`
	FreeAt    time.Time   `json:"free_at"` // when its print now ends (now when free)
	Factor    float64     `json:"factor"`  // its real time over the slicer's
	Plates    []PlanPlate `json:"plates"`  // longest first
}

// PlanPlate is a plate in a printer's part of a plan.
type PlanPlate struct {
	Plate   int       `json:"plate"`
	StartAt time.Time `json:"start_at"`
	EndAt   time.Time `json:"end_at"`
	Pieces  int       `json:"pieces,omitempty"` // pieces the print gives (serial tasks)
	// Copies is how many copies (mixed task: sets) the farm lays out for the
	// print; only in a plan by the hours of the farm.
	Copies int `json:"copies,omitempty"`
}

// planPrinter is a printer as the plan sees it.
type planPrinter struct {
	id, label string
	free      float64 // seconds from now
	ends      float64 // when the print on it now ends, without the plans of other tasks
	factor    float64
	times     map[int]float64 // plate -> slicer seconds on its model
	per       map[int]int     // plate -> pieces one print gives (serial tasks)
	// A plate laid out by the farm can hold fewer copies: one is the pieces of
	// a copy (0 = the plate is fixed), layout tells the time.
	one    int
	layout projects.Layout
}

// plateSeconds is the slicer's time of every plate on a model (0 = unknown).
func plateSeconds(mf modelFile) map[int]float64 {
	out := map[int]float64{}
	for _, pl := range mf.plates {
		if pl.TimeS > 0 {
			out[pl.Index] = float64(pl.TimeS)
		}
	}
	return out
}

// planInput collects the printers of a task for its plan. pending is the
// plate of this task just sent to a printer and not started yet (by printer).
// after is when the plans of the tasks before this one in the queue keep a
// printer busy.
func planInput(s *taskState, cands []Candidate, printers []printer.Status, paces map[string]store.PrinterPace,
	pending map[string]int, after map[string]time.Time, now time.Time) []planPrinter {
	byID := map[string]printer.Status{}
	for _, st := range printers {
		byID[st.ID] = st
	}
	var out []planPrinter
	for _, c := range cands {
		st, ok := byID[c.PrinterID]
		if !ok || c.CannotPrint || c.Held || !st.Online {
			continue
		}
		mf, ok := fileFor(s.models, c.Model)
		if !ok || mf.problem != "" {
			continue
		}
		pace, known := paces[st.ID]
		if !known || pace.Factor <= 0 {
			pace.Factor = 1
		}
		p := planPrinter{id: st.ID, label: st.Label, factor: pace.Factor, times: plateSeconds(mf)}
		if s.view.Pieces > 0 {
			p.per = map[int]int{}
			for _, pl := range mf.plates {
				tp := taskPlate(s.view.Task, pl.Index)
				p.per[pl.Index] = piecesOf(mf, tp)
				if mf.copies > 1 || (mf.mix != nil && mf.copies > 0) {
					p.one, p.layout = piecesOfOne(mf, tp), mf.layout
				}
			}
		}
		switch {
		case pending[st.ID] > 0:
			p.free = sendS + p.times[pending[st.ID]]*p.factor
		case busyState(st.State):
			if st.RemainingMin >= 0 && st.Progress > 0 {
				p.free = float64(st.RemainingMin) * 60
			} else if pace.OpenEstS > 0 {
				p.free = math.Max(0, pace.OpenStarted.Add(time.Duration(float64(pace.OpenEstS)*pace.Factor)*time.Second).Sub(now).Seconds())
			}
		}
		p.ends = p.free
		if t, ok := after[st.ID]; ok {
			p.free = math.Max(p.free, t.Sub(now).Seconds())
		}
		out = append(out, p)
	}
	return out
}

func busyState(s printer.State) bool {
	switch s {
	case printer.StatePrinting, printer.StatePaused, printer.StatePreparing, printer.StateCalibrating:
		return true
	}
	return false
}

// makePlan splits the plates left (plate -> copies) over the printers. With
// night set (a task marked "night") each printer's plates are ordered so that
// the long ones start in the night window, else longest first.
func makePlan(ps []planPrinter, left map[int]int, now time.Time, night func(time.Time) bool) *Plan {
	if len(ps) == 0 {
		return nil
	}
	// Plates with no time on a model take the longest time any model has.
	longest := map[int]float64{}
	for _, p := range ps {
		for pl, t := range p.times {
			longest[pl] = math.Max(longest[pl], t)
		}
	}
	plan := &Plan{}
	var items []int // plate numbers, one per copy
	for pl, n := range left {
		if n <= 0 {
			continue
		}
		if longest[pl] == 0 {
			plan.Unknown = append(plan.Unknown, pl)
			continue
		}
		for range n {
			items = append(items, pl)
		}
	}
	sort.Ints(plan.Unknown)
	if len(items) == 0 {
		return nil
	}
	dur := func(p planPrinter, pl int) float64 {
		t := p.times[pl]
		if t == 0 {
			t = longest[pl]
		}
		return sendS + t*p.factor
	}
	m := len(ps)
	d := make([][]float64, len(items))
	minD := make([]float64, len(items))
	// Longest plates first: the search finds good splits early.
	sort.Slice(items, func(i, j int) bool {
		a, b := longest[items[i]], longest[items[j]]
		if a != b {
			return a > b
		}
		return items[i] < items[j]
	})
	for i, pl := range items {
		d[i] = make([]float64, m)
		minD[i] = math.Inf(1)
		for k, p := range ps {
			d[i][k] = dur(p, pl)
			minD[i] = math.Min(minD[i], d[i][k])
		}
	}
	free := make([]float64, m)
	for k, p := range ps {
		free[k] = p.free
	}
	assign, span, exact := bestSplit(free, d, minD)
	plan.Exact = exact
	plan.DoneAt = now.Add(time.Duration(span) * time.Second)
	if order := inOrder(free, items, d); order > span+60 {
		plan.InOrderAt = now.Add(time.Duration(order) * time.Second)
	}
	for k, p := range ps {
		pp := PlanPrinter{PrinterID: p.id, Label: p.label, Factor: math.Round(p.factor*1000) / 1000,
			FreeAt: now.Add(time.Duration(p.free) * time.Second), Plates: []PlanPlate{}}
		var mine []int
		for i, a := range assign {
			if a == k {
				mine = append(mine, i)
			}
		}
		sort.SliceStable(mine, func(x, y int) bool { return d[mine[x]][k] > d[mine[y]][k] })
		if night != nil {
			mine = nightOrder(mine, func(i int) float64 { return d[i][k] }, p.free, now, night)
		}
		at := p.free
		for _, i := range mine {
			pp.Plates = append(pp.Plates, PlanPlate{Plate: items[i],
				StartAt: now.Add(time.Duration(at) * time.Second),
				EndAt:   now.Add(time.Duration(at+d[i][k]) * time.Second)})
			at += d[i][k]
		}
		plan.Printers = append(plan.Printers, pp)
	}
	return plan
}

// bestSplit finds the split of the items over the printers with the earliest
// end of the last one: branch and bound from the split "each item to the
// printer that ends it first", items longest first. exact is false when the
// search was cut short (the split is still the best found).
func bestSplit(free []float64, d [][]float64, minD []float64) (assign []int, span float64, exact bool) {
	m, n := len(free), len(d)
	load := append([]float64(nil), free...)
	cur := make([]int, n)
	best := make([]int, n)
	// The greedy split is the first bound.
	for i := range n {
		k := 0
		for j := 1; j < m; j++ {
			if load[j]+d[i][j] < load[k]+d[i][k] {
				k = j
			}
		}
		best[i] = k
		load[k] += d[i][k]
	}
	span = improve(free, d, best)
	copy(load, free)
	restMin := make([]float64, n+1) // sum of minD from i on
	for i := n - 1; i >= 0; i-- {
		restMin[i] = restMin[i+1] + minD[i]
	}
	nodes := 0
	var walk func(i int)
	walk = func(i int) {
		if nodes > planNodes {
			return
		}
		nodes++
		top, sum := 0.0, 0.0
		for _, l := range load {
			top = math.Max(top, l)
			sum += l
		}
		lb := math.Max(top, (sum+restMin[i])/float64(m))
		for j := i; j < n && lb < span-1; j++ { // every item left ends somewhere
			first := math.Inf(1)
			for k := range load {
				first = math.Min(first, load[k]+d[j][k])
			}
			lb = math.Max(lb, first)
		}
		if lb >= span-1 {
			return
		}
		if i == n {
			span = top
			copy(best, cur)
			return
		}
		// Printers that would end this item first are tried first.
		ks := make([]int, m)
		for k := range ks {
			ks[k] = k
		}
		sort.Slice(ks, func(a, b int) bool { return load[ks[a]]+d[i][ks[a]] < load[ks[b]]+d[i][ks[b]] })
		for _, k := range ks {
			if load[k]+d[i][k] >= span-1 {
				continue
			}
			load[k] += d[i][k]
			cur[i] = k
			walk(i + 1)
			load[k] -= d[i][k]
		}
	}
	walk(0)
	return best, span, nodes <= planNodes
}

// improve moves single items and swaps pairs between printers while the
// split ends earlier (or as early with less on the busiest printer); it
// returns the end of the split.
func improve(free []float64, d [][]float64, assign []int) float64 {
	m, n := len(free), len(d)
	load := append([]float64(nil), free...)
	for i, k := range assign {
		load[k] += d[i][k]
	}
	// score: the end first, then the sum of squares (spreads the load).
	score := func() (float64, float64) {
		sq := 0.0
		for _, l := range load {
			sq += l * l
		}
		return maxOf(load), sq
	}
	better := func(s0, q0, s1, q1 float64) bool { return s1 < s0-0.5 || (s1 < s0+0.5 && q1 < q0-1) }
	for round := 0; round < 50; round++ {
		changed := false
		s0, q0 := score()
		for i := 0; i < n; i++ {
			a := assign[i]
			for k := 0; k < m; k++ {
				if k == a {
					continue
				}
				load[a] -= d[i][a]
				load[k] += d[i][k]
				if s1, q1 := score(); better(s0, q0, s1, q1) {
					assign[i], a, s0, q0, changed = k, k, s1, q1, true
					continue
				}
				load[k] -= d[i][k]
				load[a] += d[i][a]
			}
		}
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				a, b := assign[i], assign[j]
				if a == b {
					continue
				}
				load[a] += d[j][a] - d[i][a]
				load[b] += d[i][b] - d[j][b]
				if s1, q1 := score(); better(s0, q0, s1, q1) {
					assign[i], assign[j], s0, q0, changed = b, a, s1, q1, true
					continue
				}
				load[a] -= d[j][a] - d[i][a]
				load[b] -= d[i][b] - d[j][b]
			}
		}
		if !changed {
			break
		}
	}
	return maxOf(load)
}

// inOrder is when the items end when the printer free first always takes
// the lowest plate number left.
func inOrder(free []float64, items []int, d [][]float64) float64 {
	load := append([]float64(nil), free...)
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return items[idx[a]] < items[idx[b]] })
	end := append([]float64(nil), free...)
	for _, i := range idx {
		k := 0
		for j := range load {
			if load[j] < load[k] {
				k = j
			}
		}
		load[k] += d[i][k]
		end[k] = load[k]
	}
	return maxOf(end)
}

func maxOf(xs []float64) float64 {
	top := 0.0
	for _, x := range xs {
		top = math.Max(top, x)
	}
	return top
}

// endIfStarted is when a plate would end if started on a printer now.
func endIfStarted(times map[int]float64, plate int, factor float64, now time.Time) time.Time {
	t := times[plate]
	if t == 0 {
		return time.Time{}
	}
	return now.Add(time.Duration(sendS+t*factor) * time.Second)
}

// planTask makes the plan of a task, checks its free printers for the prints
// planned and marks the plate planned next and when each plate would end if
// started now. Tasks are planned in queue order: after holds when the plans of
// the tasks before keep each printer busy, and this task's plan is added to it.
func (q *Queue) planTask(s *taskState, printers []printer.Status, paces map[string]store.PrinterPace,
	after map[string]time.Time, now time.Time, nw NightWindow, hours FarmHours, running []store.RunningPrint) {
	sentTo := map[string]int{}
	var mine []runningPrint
	q.mu.Lock()
	for _, p := range q.pending {
		if p.task == s.view.ID {
			sentTo[p.printerID] = p.plate
		}
	}
	sent := append([]pending(nil), q.pending...)
	q.mu.Unlock()
	ps := planInput(s, s.view.Printers, printers, paces, sentTo, after, now)
	byID := map[string]planPrinter{}
	for _, p := range ps {
		byID[p.id] = p
	}
	active := s.view.Status == store.TaskActive
	serial := s.view.Pieces > 0
	cal := hours.calendar(serial && s.view.Quiet)
	var due time.Time
	if serial && s.view.DueAt.After(now) {
		due = s.view.DueAt
	}

	var plan *Plan
	switch {
	case !active:
	case serial:
		plan = planSerial(ps, s.left, now, cal, due)
		s.mixPlan(plan, cal, now)
		s.extra(plan)
		s.sizes = startSizes(ps, plan, s.left, cal, now)
	default:
		var night func(time.Time) bool
		if s.view.Night {
			night = nw.In
		}
		if plan = makePlan(ps, s.left, now, night); plan != nil && cal.set() {
			plan.settle(cal, now)
			plan.InOrderAt = time.Time{}
		}
	}
	q.checkPlates(s)

	for i := range s.view.Printers {
		c := &s.view.Printers[i]
		p, ok := byID[c.PrinterID]
		if !ok || !c.Free {
			continue
		}
		for j := range c.Plates {
			times := p.times
			if p.one > 0 { // maybe not a full plate
				times = map[int]float64{c.Plates[j].Plate: float64(c.Plates[j].Check.TimeS)}
			}
			c.Plates[j].EndAt = endIfStarted(times, c.Plates[j].Plate, p.factor, now)
		}
	}
	if active && !due.IsZero() {
		for _, r := range running {
			if p, ok := byID[r.PrinterID]; ok && r.TaskID == s.view.ID {
				mine = append(mine, runningPrint{r.Plate, r.Pieces, now.Add(secs(p.ends))})
			}
		}
		for _, r := range sent {
			if p, ok := byID[r.printerID]; ok && r.task == s.view.ID {
				mine = append(mine, runningPrint{r.plate, r.pieces, now.Add(secs(p.ends))})
			}
		}
		d := &PlanDue{Ready: s.readyBy(plan, mine, due), Of: math.MaxInt}
		for _, tp := range s.view.Task.Plates {
			d.Of = min(d.Of, tp.Copies)
		}
		if d.Ready < d.Of && len(after) > 0 {
			first := append([]planPrinter(nil), ps...)
			for k := range first {
				first[k].free = first[k].ends
			}
			alone := planSerial(first, s.left, now, cal, due)
			s.mixPlan(alone, cal, now)
			if n := s.readyBy(alone, mine, due); n > d.Ready {
				d.First = n
			}
		}
		s.view.Due = d
	}
	if plan == nil {
		return
	}
	s.view.Plan = plan
	plan.keepBusy(after)
	for i := range s.view.Printers {
		c := &s.view.Printers[i]
		if !c.Free {
			continue
		}
		for _, pp := range plan.Printers {
			// Only a plate to start now: a printer the tasks before keep
			// busy gets theirs first.
			if pp.PrinterID == c.PrinterID && len(pp.Plates) > 0 && !pp.Plates[0].StartAt.After(now.Add(time.Minute)) {
				c.Next = pp.Plates[0].Plate
			}
		}
	}
}

// keepBusy adds to after until when the plan keeps its printers busy.
func (plan *Plan) keepBusy(after map[string]time.Time) {
	if plan == nil {
		return
	}
	for _, pp := range plan.Printers {
		if len(pp.Plates) > 0 {
			after[pp.PrinterID] = pp.Plates[len(pp.Plates)-1].EndAt
		}
	}
}

// startSizes are the copies to put on a plate that is started now, by printer
// and plate: what the plan gives the printer, else the most that end before
// the quiet hours (0 = none does). A plate left out may be full.
func startSizes(ps []planPrinter, plan *Plan, left map[int]int, cal calendar, now time.Time) map[string]map[int]int {
	out := map[string]map[int]int{}
	if plan == nil {
		return out
	}
	for k, p := range ps {
		sizes := map[int]int{}
		out[p.id] = sizes
		for plate, n := range left {
			if n <= 0 {
				continue
			}
			if opts := p.options(plate); cal.quiet != nil && len(opts) > 0 {
				sizes[plate] = 0
				for _, o := range opts {
					if at, ok := cal.start(now, secs(o.dur), true); ok && !at.After(now) {
						sizes[plate] = max(1, o.copies)
						break
					}
				}
			}
		}
		if k < len(plan.Printers) && len(plan.Printers[k].Plates) > 0 {
			if pl := plan.Printers[k].Plates[0]; pl.Copies > 0 && !pl.StartAt.After(now) {
				sizes[pl.Plate] = pl.Copies
			}
		}
	}
	return out
}
