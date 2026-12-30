package queue

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestPrintsNowhere(t *testing.T) {
	file := func(own, other string) []projects.File {
		return []projects.File{{
			ProjectFile: store.ProjectFile{ID: 1, Path: "slicer/a.3mf", Kind: projects.FileSlicer, Meta: []byte(`{"printer_model":"Model A"}`)},
			Slice:       &projects.SliceState{State: own, Error: "too big for A"},
			Models:      []projects.ModelSlice{{Model: "Model B", Slice: &projects.SliceState{State: other, Error: "too big for B"}}},
		}}
	}
	for _, c := range []struct {
		own, other string
		farm       []string
		want       bool
	}{
		{"cannot", "done", []string{"Model A", "Model B"}, false}, // goes to B
		{"done", "cannot", []string{"Model A", "Model B"}, false},
		{"cannot", "queued", []string{"Model A", "Model B"}, false}, // not known yet
		{"cannot", "cannot", []string{"Model A", "Model B"}, true},
		{"done", "cannot", []string{"Model B"}, true}, // the farm has no A
		{"cannot", "cannot", nil, false},
	} {
		models := variantModels(file(c.own, c.other), "", nil)
		if got := printsNowhere(models, c.farm); got != c.want {
			t.Errorf("own %s, other %s, farm %v: %v", c.own, c.other, c.farm, got)
		}
		if a, _ := fileFor(models, "Model A"); (a.problem != "") != (c.own == "cannot") {
			t.Errorf("own %s: problem %q", c.own, a.problem)
		}
	}
}
