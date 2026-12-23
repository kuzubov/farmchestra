package queue

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

func serialPrinter(id string, free, seconds float64, pieces int) planPrinter {
	return planPrinter{id: id, free: free, factor: 1, times: map[int]float64{1: seconds}, per: map[int]int{1: pieces}}
}

func planned(p *Plan) (pieces int, prints map[string]int) {
	prints = map[string]int{}
	for _, pp := range p.Printers {
		prints[pp.PrinterID] = len(pp.Plates)
		for _, pl := range pp.Plates {
			pieces += pl.Pieces
		}
	}
	return pieces, prints
}

// 10 pieces on printers that take 4, 3 and 3: one print each.
func TestSerialPlanSplit(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	ps := []planPrinter{serialPrinter("a", 0, 3600, 4), serialPrinter("b", 0, 3600, 3), serialPrinter("c", 0, 3600, 3)}
	p := serialPlan(ps, map[int]int{1: 10}, now)
	if n, prints := planned(p); n != 10 || prints["a"] != 1 || prints["b"] != 1 || prints["c"] != 1 || !p.Exact {
		t.Fatalf("plan %+v", p)
	}
	// One piece left: one print, on the printer that ends first.
	p = serialPlan(ps, map[int]int{1: 1}, now)
	if _, prints := planned(p); prints["a"]+prints["b"]+prints["c"] != 1 {
		t.Fatalf("one piece left: %+v", p)
	}
	if p := serialPlan(ps, map[int]int{1: 0}, now); p != nil {
		t.Fatalf("nothing left: %+v", p)
	}
	if p := serialPlan(ps, map[int]int{1: 4, 2: 4}, now); len(p.Unknown) != 1 || p.Unknown[0] != 2 {
		t.Fatalf("plate with no time: %+v", p)
	}
}

// The end is the earliest possible and no print can be left out.
func TestSerialPlanIsBest(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	now := time.Now()
	for round := range 300 {
		var ps []planPrinter
		for k := range 1 + r.Intn(3) {
			ps = append(ps, serialPrinter(string(rune('a'+k)), float64(r.Intn(3))*3000*r.Float64(), 1500+6000*r.Float64(), 1+r.Intn(6)))
		}
		need := 1 + r.Intn(20)
		best := math.Inf(1)
		var try func(k, pieces int, end float64)
		try = func(k, pieces int, end float64) {
			if k == len(ps) {
				if pieces >= need {
					best = math.Min(best, end)
				}
				return
			}
			for n := 0; n <= need; n++ {
				e := end
				if n > 0 {
					e = math.Max(end, ps[k].free+float64(n)*(sendS+ps[k].times[1]))
				}
				try(k+1, pieces+n*ps[k].per[1], e)
			}
		}
		try(0, 0, 0)
		p := serialPlan(ps, map[int]int{1: need}, now)
		pieces, prints := planned(p)
		if got := p.DoneAt.Sub(now).Seconds(); pieces < need || got > best+2 {
			t.Fatalf("round %d: %d of %d pieces in %.0f s, best %.0f s", round, pieces, need, got, best)
		}
		for _, q := range ps {
			if prints[q.id] > 0 && pieces-q.per[1] >= need {
				t.Fatalf("round %d: a print on %s is not needed (%d pieces, need %d)", round, q.id, pieces, need)
			}
		}
	}
}

// Several plates: every plate gets its pieces, also where a printer's project lacks one.
func TestSerialPlanPlates(t *testing.T) {
	ps := []planPrinter{
		{id: "a", factor: 1, times: map[int]float64{1: 3000, 2: 5000}, per: map[int]int{1: 4, 2: 2}},
		{id: "b", factor: 1.1, times: map[int]float64{1: 3500}, per: map[int]int{1: 3}},
	}
	p := serialPlan(ps, map[int]int{1: 10, 2: 5}, time.Now())
	got := map[int]int{}
	for _, pp := range p.Printers {
		for _, pl := range pp.Plates {
			got[pl.Plate] += pl.Pieces
			if pp.PrinterID == "b" && pl.Plate == 2 {
				t.Error("plate 2 given to a printer that has no such plate")
			}
		}
	}
	if got[1] < 10 || got[2] < 5 {
		t.Fatalf("pieces %v", got)
	}
}

func TestPiecesOf(t *testing.T) {
	mf := modelFile{model: "Bambu Lab H2D", switched: true, file: slicerFile(1, "slicer/h2s.3mf", "", "Bambu Lab H2S", ""),
		plates: []projects.PlateInfo{{Index: 1, Pieces: 8}, {Index: 2}}}
	// A switched project keeps the layout of its own model.
	if n := piecesOf(mf, store.TaskPlate{Plate: 1, PerPlate: map[string]int{"Bambu Lab H2S": 4, "Bambu Lab H2D": 9}}); n != 4 {
		t.Errorf("given by a person: %d, want 4", n)
	}
	if n := piecesOf(mf, store.TaskPlate{Plate: 1}); n != 8 {
		t.Errorf("objects on the plate: %d, want 8", n)
	}
	if n := piecesOf(mf, store.TaskPlate{Plate: 2}); n != 1 {
		t.Errorf("unknown: %d, want 1", n)
	}
}
