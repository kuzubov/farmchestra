package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// A series keeps its rows as queue tasks: they pause, resume and go together.
func TestSeries(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Heart", Kind: ProjectPermanent}
	if err := st.CreateProject(ctx, p, func(int64) string { return "heart" }); err != nil {
		t.Fatal(err)
	}
	other := &Task{ProjectID: p.ID, Sets: 1, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 1}}}
	if err := st.CreateTask(ctx, other); err != nil {
		t.Fatal(err)
	}
	row := func(v string, n int) *Task {
		return &Task{ProjectID: p.ID, Variant: v, Sets: 1, Colors: ColorsFile, Pieces: n, OnlyPrinters: []string{"p2"},
			Plates: []TaskPlate{{Plate: 1, Copies: n, PerPlate: map[string]int{"H2S": 2}}}}
	}
	sr := &Series{Name: "Hearts", Notes: "n"}
	if err := st.CreateSeries(ctx, sr, []*Task{row("a", 2), row("b", 10)}); err != nil {
		t.Fatal(err)
	}
	ids, err := st.SeriesTaskIDs(ctx, sr.ID)
	if err != nil || len(ids) != 2 {
		t.Fatalf("rows %v %v", ids, err)
	}
	a, err := st.GetTask(ctx, ids[0])
	if err != nil || a.Series != "Hearts" || a.SeriesID != sr.ID || len(a.OnlyPrinters) != 1 || a.Plates[0].PerPlate["H2S"] != 2 {
		t.Fatalf("row %+v %v", a, err)
	}
	// A done row stays done when the series is paused; other tasks are not touched.
	if _, err := st.SetTaskPlate(ctx, ids[0], TaskPlate{Plate: 1, Copies: 2, Done: 2}, "", a.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSeriesPaused(ctx, sr.ID, true); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{ids[0]: TaskDone, ids[1]: TaskPaused, other.ID: TaskActive} {
		if g, _ := st.GetTask(ctx, id); g.Status != want {
			t.Fatalf("task %d is %s, want %s", id, g.Status, want)
		}
	}
	if err := st.DeleteSeries(ctx, sr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetTask(ctx, ids[1]); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("row left: %v", err)
	}
	if _, err := st.GetTask(ctx, other.ID); err != nil {
		t.Fatalf("other task gone: %v", err)
	}
	if err := st.DeleteSeries(ctx, 0); !errors.Is(err, ErrSeriesNotFound) {
		t.Fatalf("no series: %v", err)
	}
}
