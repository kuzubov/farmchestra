package queue

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

func slicerFile(id int64, path, variant, model, state string) projects.File {
	f := projects.File{ProjectFile: store.ProjectFile{ID: id, Path: path, Kind: projects.FileSlicer,
		Meta: []byte(`{"printer_model":"` + model + `"}`)}, Variant: variant}
	if state != "" {
		f.Slice = &projects.SliceState{State: state}
	}
	return f
}

// One file per printer model and variant: the one that slices wins over one
// that failed, whatever their names.
func TestVariantFiles(t *testing.T) {
	files := []projects.File{
		slicerFile(1, "slicer/a_k2.3mf", "", "Creality K2 Plus", "failed"),
		slicerFile(2, "slicer/b_k2_orca.3mf", "", "Creality K2 Plus", "done"),
		slicerFile(3, "slicer/h2s.3mf", "", "Bambu Lab H2S", "queued"),
		slicerFile(4, "slicer/50mm/h2s.3mf", "50mm", "Bambu Lab H2S", "done"),
		{ProjectFile: store.ProjectFile{ID: 5, Path: "source/cat.stl", Kind: projects.FileModel}},
	}
	got := variantFiles(files, "")
	if len(got) != 2 || got[0].ID != 2 || got[1].ID != 3 {
		t.Fatalf("main variant %+v", got)
	}
	if mf, ok := fileFor(variantModels(files, "", nil), "K2 Plus"); !ok || mf.file.ID != 2 || mf.switched {
		t.Fatalf("file for K2 %+v", mf)
	}
	if got := variantFiles(files, "50mm"); len(got) != 1 || got[0].ID != 4 {
		t.Fatalf("50mm %+v", got)
	}
	if files[0].ID != 1 {
		t.Fatal("input reordered")
	}
}

func TestStartedOrder(t *testing.T) {
	task := func(id int64, done int) store.Task {
		return store.Task{ID: id, Status: store.TaskActive, Plates: []store.TaskPlate{{Plate: 1, Copies: 1, Done: done}}}
	}
	// 1 waits, 2 has a plate printed, 3 waits, 4 waits, 5 prints now.
	list := []store.Task{task(1, 0), task(2, 1), task(3, 0), task(4, 0), task(5, 0)}
	printing := map[int64]map[int]int{5: {1: 1}}
	got, pos := startedOrder(list, printing, 4)
	want := []int64{2, 5, 4, 1, 3}
	if pos != 3 || len(got) != len(want) {
		t.Fatalf("order %v pos %d", got, pos)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	// Nothing started yet: the task becomes the first.
	if got, pos := startedOrder([]store.Task{task(1, 0), task(2, 0)}, nil, 2); pos != 1 || got[0] != 2 || got[1] != 1 {
		t.Fatalf("first %v %d", got, pos)
	}
	if !taskStarted(task(9, 0), map[int]int{2: 1}) || taskStarted(task(9, 0), map[int]int{2: 0}) {
		t.Fatal("taskStarted")
	}
}
