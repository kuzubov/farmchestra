package queue

import (
	"slices"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestLayOut(t *testing.T) {
	heart := projects.Layout{State: "done", Max: 5, TimeS1: 1920, TimeSMax: 7800, WeightG1: 8, WeightGMax: 40}
	fresh := func() modelFile {
		return modelFile{model: "Bambu Lab H2S", file: projects.File{ProjectFile: store.ProjectFile{Meta: []byte(`{"printer_model":"Bambu Lab H2S"}`)}},
			plates: []projects.PlateInfo{{Index: 1, Pieces: 4, TimeS: 1920, WeightG: 8,
				Grams: []projects.FilamentGrams{{Slot: 1, UsedG: 8}}}}}
	}
	one := store.TaskPlate{Plate: 1, PerPlate: map[string]int{"Bambu Lab H2S": 1}}

	mf := fresh()
	first := mf.plates
	mf.layOut(heart, 3)
	if mf.copies != 3 || mf.plates[0].TimeS != 4860 || mf.plates[0].Grams[0].UsedG != 24 {
		t.Fatalf("%+v", mf)
	}
	if first[0].TimeS != 1920 || first[0].Grams[0].UsedG != 8 {
		t.Fatal("the shared plates were changed")
	}
	if n := piecesOf(mf, one); n != 3 {
		t.Fatalf("%d pieces", n)
	}
	mf = fresh() // more asked than fit
	if mf.layOut(heart, 60); mf.copies != 5 || mf.plates[0].TimeS != 7800 {
		t.Fatalf("%+v", mf)
	}
	mf = fresh() // not known yet: nothing starts with a wrong number
	if mf.layOut(projects.Layout{State: "working"}, 3); mf.problem == "" || mf.copies > 1 {
		t.Fatalf("%+v", mf)
	}
	mf = fresh() // cannot be laid out: its own layout, one copy
	if mf.layOut(projects.Layout{State: "cannot"}, 3); mf.problem != "" || mf.copies > 1 || piecesOf(mf, one) != 1 {
		t.Fatalf("%+v", mf)
	}
}

// The last plate takes only what is missing, the plan and the start alike.
func TestSmallerLastPlate(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	l := projects.Layout{State: "done", Max: 5, TimeS1: 1000, TimeSMax: 5000}
	printerOf := func(id string, most, one int) planPrinter {
		return planPrinter{id: id, factor: 1, times: map[int]float64{1: float64(l.Time(most))}, per: map[int]int{1: most * one}, one: one, layout: l}
	}
	for _, c := range []struct {
		ps     []planPrinter
		need   int
		pieces int
		secs   int
	}{
		{[]planPrinter{printerOf("a", 4, 1)}, 7, 7, 2*sendS + 4000 + 3000},
		{[]planPrinter{printerOf("a", 4, 1)}, 8, 8, 2*sendS + 8000},
		{[]planPrinter{printerOf("a", 5, 1)}, 1, 1, sendS + 1000},
		{[]planPrinter{printerOf("a", 4, 1), printerOf("b", 4, 1)}, 5, 5, sendS + 4000},
		{[]planPrinter{printerOf("a", 3, 2)}, 7, 8, 2*sendS + 3000 + 1000}, // two pieces in a copy
	} {
		p := serialPlan(c.ps, map[int]int{1: c.need}, now)
		if n, _ := planned(p); n != c.pieces || p.DoneAt.Sub(now) != time.Duration(c.secs)*time.Second {
			t.Errorf("%d needed: %d pieces in %v, plan %+v", c.need, n, p.DoneAt.Sub(now), p.Printers)
		}
	}
	mf := modelFile{copies: 4, plates: []projects.PlateInfo{{Index: 1, Pieces: 2}}} // two pieces in a copy
	tp := store.TaskPlate{Plate: 1}
	for left, want := range map[int]int{1: 1, 2: 1, 3: 2, 7: 4, 8: 4, 100: 4} {
		if got := mf.copiesFor(tp, left); got != want {
			t.Errorf("%d left: %d copies, want %d", left, got, want)
		}
	}
	mf.copies = 0
	if mf.copiesFor(tp, 1) != 0 {
		t.Error("a fixed plate was changed")
	}
}

// A person may ask for fewer copies than planned, and for more only on purpose.
func TestAskedCopies(t *testing.T) {
	laid, fixed := modelFile{copies: 6}, modelFile{copies: 1}
	mixed := modelFile{copies: 6, mix: &projects.Mix{}}
	for _, c := range []struct {
		want, asked int
		more        bool
		mf          modelFile
		get         int
	}{
		{4, 0, false, laid, 4}, {4, 2, false, laid, 2}, {4, 6, false, laid, 4},
		{4, 6, true, laid, 6}, {4, 9, true, laid, 6}, {4, 2, true, laid, 2},
		{4, 6, true, mixed, 4}, {1, 3, true, fixed, 1},
	} {
		if got := askedCopies(c.want, c.asked, c.more, c.mf); got != c.get {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestKeepBusy(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	ps := []planPrinter{{id: "a", factor: 1, times: map[int]float64{1: 1000}, per: map[int]int{1: 1}},
		{id: "b", factor: 1, free: 1e6, times: map[int]float64{1: 1000}, per: map[int]int{1: 1}}}
	after := map[string]time.Time{}
	(*Plan)(nil).keepBusy(after)
	serialPlan(ps, map[int]int{1: 2}, now).keepBusy(after)
	if want := now.Add(2 * (sendS + 1000) * time.Second); len(after) != 1 || !after["a"].Equal(want) {
		t.Errorf("busy %v, want a until %v", after, want)
	}
}

func TestPiecesLeft(t *testing.T) {
	for _, c := range []struct{ copies, done, printing, spare, want int }{
		{10, 0, 0, 0, 10}, {10, 4, 3, 0, 3}, {10, 4, 8, 0, 0},
		{10, 0, 0, 10, 12}, // 12 * 0.9 = 10.8, 11 would give 9.9
		{9, 0, 0, 10, 10},  // exactly
		{10, 0, 10, 10, 2}, // the spare starts with the rest
		{10, 10, 0, 10, 0}, // enough good ones: no spare any more
		{10, 9, 0, 10, 2},  // one missing
		{10, 12, 0, 50, 0}, // more than enough
		{100, 0, 0, 50, 200},
	} {
		if got := piecesLeft(c.copies, c.done, c.printing, c.spare); got != c.want {
			t.Errorf("%+v: got %d", c, got)
		}
	}
}

func TestLayoutChoices(t *testing.T) {
	for most, want := range map[int][]int{0: {1}, 1: {1}, 5: {1, 2, 3, 4, 5}, 7: {1, 2, 4, 7}, 8: {1, 2, 4, 8}, 40: {1, 2, 4, 8, 16, 32, 40}} {
		if got := layoutChoices(most); !slices.Equal(got, want) {
			t.Errorf("%d: %v", most, got)
		}
	}
}
