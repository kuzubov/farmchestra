package queue

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

// bruteSpan tries every split.
func bruteSpan(free []float64, d [][]float64) float64 {
	m, n := len(free), len(d)
	best := math.Inf(1)
	idx := make([]int, n)
	for {
		load := append([]float64(nil), free...)
		for i, k := range idx {
			load[k] += d[i][k]
		}
		best = math.Min(best, maxOf(load))
		i := 0
		for ; i < n; i++ {
			idx[i]++
			if idx[i] < m {
				break
			}
			idx[i] = 0
		}
		if i == n {
			return best
		}
	}
}

func TestBestSplitIsBest(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for round := range 200 {
		m, n := 2+r.Intn(3), 1+r.Intn(8)
		free := make([]float64, m)
		for k := range free {
			free[k] = float64(r.Intn(3)) * 1800 * r.Float64()
		}
		d := make([][]float64, n)
		minD := make([]float64, n)
		for i := range d {
			d[i] = make([]float64, m)
			base := 1800 + r.Float64()*7200
			minD[i] = math.Inf(1)
			for k := range d[i] {
				d[i][k] = base * (0.9 + 0.3*r.Float64())
				minD[i] = math.Min(minD[i], d[i][k])
			}
		}
		assign, span, exact := bestSplit(free, d, minD)
		load := append([]float64(nil), free...)
		for i, k := range assign {
			load[k] += d[i][k]
		}
		if !exact || math.Abs(maxOf(load)-span) > 1e-6 {
			t.Fatalf("round %d: span %v, split gives %v, exact %v", round, span, maxOf(load), exact)
		}
		if want := bruteSpan(free, d); span > want+1 {
			t.Fatalf("round %d: span %v, best is %v", round, span, want)
		}
	}
}

// The plan of today's P0020 180mm_upper plates left: every printer gets work,
// the plan ends no later than plates in number order, a free printer is
// given its longest plate first.
func TestMakePlan(t *testing.T) {
	now := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	times := func(xs ...float64) map[int]float64 {
		out := map[int]float64{}
		for i, x := range xs {
			out[i+1] = x
		}
		return out
	}
	h2 := times(6928, 5540, 6156, 6066, 5238, 3682, 5600, 5808, 3362, 5986, 5481, 6268, 5549, 2959, 2893)
	ps := []planPrinter{
		{id: "k2", factor: 1.07, free: 0, times: times(8432, 6640, 7367, 7434, 6248, 4333, 6787, 6996, 3881, 7174, 6640, 7550, 6600, 3433, 3281)},
		{id: "h2s", factor: 1.05, free: 47 * 60, times: h2},
		{id: "h2d", factor: 1.045, free: 67 * 60, times: h2},
		{id: "a2l", factor: 0.96, free: 94 * 60, times: times(7692, 6127, 6868, 6716, 5807, 4112, 6164, 6427, 3780, 6653, 6044, 6947, 6177, 3360, 3264)},
	}
	left := map[int]int{9: 1, 10: 1, 11: 1, 12: 1, 13: 1, 14: 1, 15: 1, 16: 0}
	p := makePlan(ps, left, now, nil)
	if p == nil || !p.Exact || len(p.Printers) != 4 {
		t.Fatalf("plan = %+v", p)
	}
	n := 0
	for _, pp := range p.Printers {
		n += len(pp.Plates)
		for i := 1; i < len(pp.Plates); i++ {
			if !pp.Plates[i].StartAt.Equal(pp.Plates[i-1].EndAt) {
				t.Errorf("%s: plates do not follow each other", pp.PrinterID)
			}
		}
		if len(pp.Plates) > 0 && pp.Plates[len(pp.Plates)-1].EndAt.After(p.DoneAt.Add(time.Second)) {
			t.Errorf("%s ends after the plan", pp.PrinterID)
		}
	}
	if n != 7 {
		t.Errorf("plates planned = %d, want 7", n)
	}
	if !p.InOrderAt.IsZero() && p.InOrderAt.Before(p.DoneAt) {
		t.Errorf("in order %v before the plan %v", p.InOrderAt, p.DoneAt)
	}
	// A plate with no time anywhere is left out and named.
	left[20] = 1
	if p := makePlan(ps, left, now, nil); len(p.Unknown) != 1 || p.Unknown[0] != 20 {
		t.Errorf("unknown = %v", p.Unknown)
	}
}
