package queue

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestMixCounts(t *testing.T) {
	mix := &projects.Mix{Kinds: []projects.MixKind{{Each: 1}, {Each: 2}}}
	for _, c := range []struct{ left, want []int }{{[]int{10, 20}, []int{3, 6}}, {[]int{1, 5}, []int{1, 5}}, {[]int{0, 9}, []int{0, 6}}} {
		if got := mixCounts(mix, c.left, 3); !slices.Equal(got, c.want) {
			t.Errorf("left %v: %v, want %v", c.left, got, c.want)
		}
	}
}

// The plan of a mixed task counts sets; its prints together give exactly what is left.
func TestMixPlan(t *testing.T) {
	mix := &projects.Mix{Kinds: []projects.MixKind{
		{Each: 1, Filaments: []int{1}, Grams: []float64{80}}, {Each: 2, Filaments: []int{1}, Grams: []float64{10}}}}
	l := projects.Layout{State: "done", Max: 4, TimeS1: 1000, TimeSMax: 3400}
	mf := modelFile{mix: mix, model: "H2S", plates: []projects.PlateInfo{{Index: 1, Pieces: 2, TimeS: 1000}}}
	mf.layOut(l, mixSets)
	if mf.copies != 4 || piecesOf(mf, store.TaskPlate{Plate: 1}) != 4 {
		t.Fatalf("%d sets on a plate", mf.copies)
	}
	s := &taskState{view: &TaskView{}, models: []modelFile{mf}, kinds: []int{5, 11}}
	if s.setsLeft() != 6 {
		t.Fatalf("%d sets left", s.setsLeft())
	}
	now := time.Now()
	ps := []planPrinter{{id: "a", factor: 1, times: plateSeconds(mf), per: map[int]int{1: 4}, one: 1, layout: l}}
	plan := serialPlan(ps, map[int]int{1: s.setsLeft()}, now)
	s.mixPlan(plan, calendar{}, now)
	var got []int
	for _, pl := range plan.Printers[0].Plates {
		got = append(got, pl.Pieces)
	}
	if !reflect.DeepEqual(got, []int{12, 4}) { // 4+8, then 1+3
		t.Fatalf("pieces %v", got)
	}
	// The second print: 1+3 products of 2 sets, 110 of 200 g.
	last := plan.Printers[0].Plates[1]
	want := sendS + float64(l.Time(2))*110/200
	if d := last.EndAt.Sub(last.StartAt).Seconds(); math.Abs(d-want) > 1 || !plan.DoneAt.Equal(last.EndAt) {
		t.Fatalf("last print %v s, want %v", d, want)
	}
}

func TestMixGroups(t *testing.T) {
	row := func(c ...string) mixRow { return mixRow{colours: c} }
	rows := []mixRow{row("a", "b"), row("b", "c", "d"), row("e"), row("a")}
	size := func(g [][]mixRow) []int {
		var out []int
		for _, r := range g {
			out = append(out, len(r))
		}
		return out
	}
	if got := size(mixGroups(rows, 4)); !slices.Equal(got, []int{3, 1}) {
		t.Errorf("4 slots: %v", got)
	}
	if got := size(mixGroups(rows, 0)); !slices.Equal(got, []int{4}) {
		t.Errorf("no limit: %v", got)
	}
}
