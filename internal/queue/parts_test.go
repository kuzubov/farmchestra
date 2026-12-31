package queue

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/launch"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestPartPlates(t *testing.T) {
	tp := store.TaskPlate{Plate: 1013, Of: 13, Copies: 1, Share: 0.5, Parts: []store.PartRef{{Key: "glyph_0058", Label: "X"}}}
	task := store.Task{Plates: []store.TaskPlate{{Plate: 13, Copies: 1, Done: 1}, tp}}
	own := []projects.PlateInfo{{Index: 13, Name: "cutter_13", Pieces: 1, TimeS: 5600, WeightG: 80, Grams: []projects.FilamentGrams{{Slot: 1, UsedG: 80}}}}
	mf := modelFile{plates: own}
	mf.partPlates(task)
	if len(mf.plates) != 2 || len(own) != 1 || own[0].Grams[0].UsedG != 80 {
		t.Fatalf("plates %+v, own %+v", mf.plates, own)
	}
	if p := mf.plates[1]; p.Index != 1013 || p.TimeS != 3100 || p.WeightG != 40 || p.Grams[0].UsedG != 40 {
		t.Errorf("plate of the X: %+v", p)
	}
	var opt launch.Options
	partOptions(&opt, task.Plates[0])
	if opt.TaskPlate != 0 || opt.Parts != nil {
		t.Errorf("whole plate: %+v", opt)
	}
	partOptions(&opt, tp)
	if opt.TaskPlate != 1013 || len(opt.Parts) != 1 || opt.Parts[0] != "glyph_0058" || opt.Only != "X" || tp.Real() != 13 {
		t.Errorf("only the X: %+v", opt)
	}
}
