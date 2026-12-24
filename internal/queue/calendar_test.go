package queue

import (
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Monday to Friday 08:00-18:00 with a break at noon.
func office() *WorkHours {
	w := &WorkHours{}
	for d := range 5 {
		w.Days[d] = []NightWindow{{"08:00", "12:00"}, {"13:00", "18:00"}}
	}
	return w
}

// at is a time of the week of Monday 2027-03-01.
func at(day, hour, minute int) time.Time {
	return time.Date(2027, 3, 1+day, hour, minute, 0, 0, time.Local)
}

// layoutPrinter lays out up to n products; one takes h1 hours, n take hn.
func layoutPrinter(id string, n int, h1, hn float64) planPrinter {
	return planPrinter{id: id, label: id, factor: 1, one: 1, per: map[int]int{1: n}, times: map[int]float64{1: hn * 3600},
		layout: projects.Layout{State: "done", Max: n, TimeS1: int(h1 * 3600), TimeSMax: int(hn * 3600)}}
}

func piecesOfPlan(pp PlanPrinter) (out []int) {
	for _, pl := range pp.Plates {
		out = append(out, pl.Pieces)
	}
	return out
}

func TestCalendarOpen(t *testing.T) {
	cal := calendar{work: office()}
	for _, c := range [][2]time.Time{
		{at(0, 9, 0), at(0, 9, 0)},
		{at(0, 12, 0), at(0, 13, 0)}, // the break
		{at(0, 17, 44), at(0, 17, 44)},
		{at(0, 17, 45), at(1, 8, 0)}, // too close to the end of the day
		{at(4, 19, 0), at(7, 8, 0)},  // the weekend
	} {
		if got := cal.open(c[0]); !got.Equal(c[1]) {
			t.Errorf("open(%v) = %v, want %v", c[0], got, c[1])
		}
	}
	if err := (&WorkHours{}).check(); err == nil {
		t.Error("a week without hours was taken")
	}
	bad := &WorkHours{}
	bad.Days[0] = []NightWindow{{"08:00", "12:00"}, {"11:00", "18:00"}}
	if bad.check() == nil {
		t.Error("overlapping hours were taken")
	}
	bad.Days[0] = []NightWindow{{"18:00", "00:00"}}
	if err := bad.check(); err != nil {
		t.Error("until midnight:", err)
	}
}

func TestQuietStart(t *testing.T) {
	cal := calendar{work: office(), quiet: &NightWindow{"22:00", "07:00"}}
	if got, ok := cal.start(at(0, 15, 0), 6*time.Hour+45*time.Minute, false); !ok || !got.Equal(at(0, 15, 0)) {
		t.Errorf("fits before the quiet hours: %v %v", got, ok)
	}
	if got, ok := cal.start(at(0, 17, 0), 6*time.Hour, false); !ok || !got.Equal(at(1, 8, 0)) {
		t.Errorf("must wait for the morning: %v %v", got, ok)
	}
	if _, ok := cal.start(at(0, 9, 0), 14*time.Hour+46*time.Minute, false); ok {
		t.Error("longer than the time between the quiet hours")
	}
}

// In the afternoon a print that ends in the evening keeps the printer idle all
// night: the plate is filled for the night instead.
func TestCalendarFillsTheNight(t *testing.T) {
	now := at(0, 16, 0)
	ps := []planPrinter{layoutPrinter("a", 10, 1.5, 14)}
	plan := calendarPlan(ps, 1, 12, now, calendar{work: office()}, time.Time{})
	if plan == nil {
		t.Fatal("no plan")
	}
	pl := plan.Printers[0].Plates
	if !slices.ContainsFunc(pl, func(p PlanPlate) bool {
		return p.Pieces >= 9 && p.EndAt.After(at(1, 0, 0)) && p.EndAt.Before(at(1, 9, 0))
	}) {
		t.Fatalf("the night is not used: %v", piecesOfPlan(plan.Printers[0]))
	}
	if n := sum(piecesOfPlan(plan.Printers[0])); n != 12 {
		t.Fatalf("%d pieces", n)
	}
	if last := pl[len(pl)-1]; last.StartAt.Before(at(1, 8, 0)) || !plan.DoneAt.Equal(last.EndAt) {
		t.Fatalf("second print %v - %v, done %v", last.StartAt, last.EndAt, plan.DoneAt)
	}
}

func TestCalendarQuiet(t *testing.T) {
	cal := calendar{work: office(), quiet: &NightWindow{"22:00", "07:00"}}
	now := at(0, 16, 0)
	ps := []planPrinter{layoutPrinter("a", 10, 1.5, 14)}
	left := map[int]int{1: 12}
	plan := planSerial(ps, left, now, cal, time.Time{})
	if plan == nil || plan.Note != "" {
		t.Fatalf("plan %+v", plan)
	}
	for _, pl := range plan.Printers[0].Plates {
		if cal.quietAt(pl.StartAt).Before(pl.EndAt) {
			t.Errorf("prints in the quiet hours: %v - %v", pl.StartAt, pl.EndAt)
		}
	}
	if n := sum(piecesOfPlan(plan.Printers[0])); n != 12 {
		t.Fatalf("%d pieces", n)
	}
	// What is put on the plate now ends before the quiet hours.
	n := startSizes(ps, plan, left, cal, now)["a"][1]
	if n < 1 || now.Add(secs(sendS+float64(ps[0].layout.Time(n)))).After(at(0, 22, 0)) {
		t.Fatalf("%d products now", n)
	}
	late := at(0, 21, 30)
	if n := startSizes(ps, planSerial(ps, left, late, cal, time.Time{}), left, cal, late)["a"][1]; n != 0 {
		t.Fatalf("%d products at 21:30", n)
	}
	// A plate of 20 hours never fits.
	long := []planPrinter{{id: "a", factor: 1, per: map[int]int{1: 1}, times: map[int]float64{1: 72000}}}
	if plan := planSerial(long, map[int]int{1: 2}, now, cal, time.Time{}); plan == nil || plan.Note == "" {
		t.Fatalf("no note: %+v", plan)
	}
}

// As many as possible by the due time, the rest after it.
func TestCalendarDue(t *testing.T) {
	now, due := at(0, 8, 0), at(0, 17, 0)
	ps := []planPrinter{layoutPrinter("a", 10, 1, 10), layoutPrinter("b", 10, 1, 10)}
	plan := calendarPlan(ps, 1, 40, now, calendar{work: office()}, due)
	s := &taskState{view: &TaskView{Task: store.Task{Plates: []store.TaskPlate{{Plate: 1, Copies: 40}}}}}
	if n := s.readyBy(plan, nil, due); n != 16 { // 8 h of printing on each after the start and the breaks
		t.Fatalf("%d ready by the due time: %v %v", n, piecesOfPlan(plan.Printers[0]), piecesOfPlan(plan.Printers[1]))
	}
	if n := sum(piecesOfPlan(plan.Printers[0])) + sum(piecesOfPlan(plan.Printers[1])); n != 40 {
		t.Fatalf("%d pieces", n)
	}
	run := []runningPrint{{plate: 1, pieces: 3, ends: at(0, 16, 0)}, {plate: 1, pieces: 5, ends: at(0, 18, 0)}}
	if n := s.readyBy(nil, run, due); n != 3 {
		t.Fatalf("%d of the running prints", n)
	}
}

// The plan is never later than any other way to print the pieces.
func TestCalendarPlanBest(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for i := range 60 {
		cal := calendar{work: office()}
		if i%3 == 0 {
			cal.quiet = &NightWindow{"22:00", "07:00"}
		}
		now := at(rnd.Intn(5), 8+rnd.Intn(10), 0)
		var ps []planPrinter
		for k := range 1 + rnd.Intn(2) {
			p := layoutPrinter(string(rune('a'+k)), 1+rnd.Intn(4), 1+2*rnd.Float64(), 0)
			p.layout.TimeSMax = int(float64(p.layout.TimeS1) * (1 + 0.8*float64(p.per[1]-1)))
			p.free = float64(rnd.Intn(2)) * 7200
			ps = append(ps, p)
		}
		need := 1 + rnd.Intn(6)
		plan := calendarPlan(ps, 1, need, now, cal, time.Time{})
		if plan == nil {
			t.Fatalf("case %d: no plan", i)
		}
		got := 0
		for _, pp := range plan.Printers {
			got += sum(piecesOfPlan(pp))
			for j, pl := range pp.Plates {
				if at, _ := cal.start(pl.StartAt, pl.EndAt.Sub(pl.StartAt), j == 0 && pl.StartAt.Equal(now)); !at.Equal(pl.StartAt) {
					t.Fatalf("case %d: starts at %v", i, pl.StartAt)
				}
			}
		}
		if got != need {
			t.Fatalf("case %d: %d pieces of %d", i, got, need)
		}
		if best := bruteEnd(ps, need, now, cal); plan.DoneAt.Sub(best) > 40*time.Minute {
			t.Errorf("case %d: done %v, best %v (need %d)", i, plan.DoneAt, best, need)
		}
	}
}

// bruteEnd tries every sequence of prints on every printer.
func bruteEnd(ps []planPrinter, need int, now time.Time, cal calendar) time.Time {
	best := now.AddDate(1, 0, 0)
	free := make([]time.Time, len(ps))
	for k, p := range ps {
		free[k] = now.Add(secs(p.free))
	}
	var walk func(k, left int, free []time.Time, end time.Time)
	walk = func(k, left int, free []time.Time, end time.Time) {
		if !end.Before(best) {
			return
		}
		if left <= 0 {
			best = end
			return
		}
		if k == len(ps) {
			return
		}
		walk(k+1, left, free, end)
		for _, o := range ps[k].options(1) {
			s, ok := cal.start(free[k], secs(o.dur), !free[k].After(now))
			if !ok {
				continue
			}
			next := slices.Clone(free)
			next[k] = s.Add(secs(o.dur))
			e := end
			if next[k].After(e) {
				e = next[k]
			}
			walk(k, left-o.pieces, next, e)
		}
	}
	walk(0, need, free, now)
	return best
}

func BenchmarkCalendarPlan(b *testing.B) {
	var ps []planPrinter
	for k := range 6 {
		ps = append(ps, layoutPrinter(string(rune('a'+k)), 20, 1, 15))
	}
	for b.Loop() {
		calendarPlan(ps, 1, 2000, at(0, 9, 0), calendar{work: office(), quiet: &NightWindow{"22:00", "07:00"}}, at(3, 17, 0))
	}
}
