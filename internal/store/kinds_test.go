package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestMixedTask(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Mix", Kind: ProjectOneOff}
	if err := st.CreateProject(ctx, p, func(int64) string { return "mix" }); err != nil {
		t.Fatal(err)
	}
	tk := &Task{ProjectID: p.ID, Sets: 1, Pieces: 5, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 5}},
		Kinds: []TaskKind{{Name: "A", ProjectID: 7, Pieces: 2}, {Name: "B", ProjectID: 8, Variant: "v", Pieces: 3}}}
	if err := st.CreateTask(ctx, tk); err != nil {
		t.Fatal(err)
	}
	expect := func(what string, done, a, b int, status string) {
		t.Helper()
		got, err := st.GetTask(ctx, tk.ID)
		if err != nil || len(got.Kinds) != 2 || got.Plates[0].Done != done || got.Kinds[0].Done != a || got.Kinds[1].Done != b || got.Status != status {
			t.Fatalf("%s: %+v %v, want done %d (%d, %d), %s", what, got, err, done, a, b, status)
		}
	}
	print := func(a, b int) int64 {
		t.Helper()
		j := &Job{PrinterID: "x", StartedAt: time.Now(), TaskID: tk.ID, TaskPlate: 1, TaskPieces: a + b, TaskKinds: []int{a, b}}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if n, err := st.KindsPrinting(ctx); err != nil || len(n[tk.ID]) != 2 || n[tk.ID][1] != b {
			t.Fatalf("printing %v %v", n, err)
		}
		if err := st.EndJob(ctx, j.ID, "finished", "", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := st.CountTaskJob(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	first := print(1, 3)
	expect("first", 4, 1, 3, TaskActive)
	if err := st.SetJobGood(ctx, first, 2, nil); !errors.Is(err, ErrKindsNeeded) {
		t.Fatalf("good without the kinds: %v", err)
	}
	if err := st.SetJobGood(ctx, first, 0, []int{2, 0}); !errors.Is(err, ErrGoodPieces) {
		t.Fatalf("more good than there are: %v", err)
	}
	if err := st.SetJobGood(ctx, first, 0, []int{1, 2}); err != nil {
		t.Fatal(err)
	}
	expect("one B bad", 3, 1, 2, TaskActive)
	second := print(2, 0) // a surplus A does not stand in for the missing B
	expect("surplus", 4, 3, 2, TaskActive)
	if err := st.RejectJob(ctx, second, "bad", time.Now()); err != nil {
		t.Fatal(err)
	}
	expect("rejected", 3, 1, 2, TaskActive)
	if err := st.UnrejectJob(ctx, second); err != nil {
		t.Fatal(err)
	}
	expect("undone", 4, 3, 2, TaskActive)
	if err := st.SetTaskKind(ctx, tk.ID, 2, 2); err != nil {
		t.Fatal(err)
	}
	expect("fewer asked", 4, 3, 2, TaskDone)
	if err := st.CorrectEstimatedEnd(ctx, second, "failed"); err != nil {
		t.Fatal(err)
	}
	expect("corrected", 3, 1, 2, TaskActive)
	if jk, err := st.JobKinds(ctx, second); err != nil || len(jk) != 2 || jk[0].Good != 0 || jk[0].Pieces != 2 || jk[0].Name != "A" {
		t.Fatalf("kinds of the print %+v %v", jk, err)
	}
	if pp, err := st.PlatePrints(ctx, tk.ID, 1); err != nil || len(pp) != 1 || len(pp[0].Kinds) != 2 || pp[0].Kinds[1].Name != "B" {
		t.Fatalf("prints %+v %v", pp, err)
	}
	if err := st.SetTaskKind(ctx, tk.ID, 3, 2); !errors.Is(err, ErrNoKind) {
		t.Fatal(err)
	}
	if err := st.DeleteTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if k, _ := st.taskKinds(ctx, 0); len(k) != 0 {
		t.Fatalf("kinds left behind: %v", k)
	}
}
