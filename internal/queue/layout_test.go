package queue

import (
	"slices"
	"testing"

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
