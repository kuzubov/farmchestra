package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// 10 pieces, 4 on a plate: three plates with one bad piece each give 9, so a
// fourth is needed.
func TestSerialTask(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Keychain", Kind: ProjectPermanent}
	if err := st.CreateProject(ctx, p, func(int64) string { return "keychain" }); err != nil {
		t.Fatal(err)
	}
	per := map[string]int{"Bambu Lab H2S": 4}
	tk := &Task{ProjectID: p.ID, Sets: 1, Pieces: 10, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 10, PerPlate: per}}}
	if err := st.CreateTask(ctx, tk); err != nil {
		t.Fatal(err)
	}
	if last, err := st.LastPerPlate(ctx, p.ID, ""); err != nil || last[1]["Bambu Lab H2S"] != 4 {
		t.Fatalf("last per plate %v %v", last, err)
	}
	expect := func(what string, done int, status string) {
		t.Helper()
		got, err := st.GetTask(ctx, tk.ID)
		if err != nil || got.Pieces != 10 || got.Plates[0].Done != done || got.Status != status {
			t.Fatalf("%s: %+v %v, want done %d, %s", what, got, err, done, status)
		}
	}
	print := func(result string) int64 {
		t.Helper()
		j := &Job{PrinterID: "x", StartedAt: time.Now(), TaskID: tk.ID, TaskPlate: 1, TaskPieces: 4}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if n, _ := st.TaskPrinting(ctx); n[tk.ID][1] != 4 {
			t.Fatalf("printing %v, want 4 pieces", n)
		}
		if err := st.SetJobGood(ctx, j.ID, 1, nil); !errors.Is(err, ErrJobRunning) {
			t.Fatalf("good pieces of a running print: %v", err)
		}
		if err := st.EndJob(ctx, j.ID, result, "", time.Now()); err != nil {
			t.Fatal(err)
		}
		if result == "finished" {
			if err := st.CountTaskJob(ctx, j.ID); err != nil {
				t.Fatal(err)
			}
		}
		return j.ID
	}
	good := func(id int64, n int) {
		t.Helper()
		if err := st.SetJobGood(ctx, id, n, nil); err != nil {
			t.Fatal(err)
		}
	}
	good(print("finished"), 3)
	good(print("finished"), 3)
	third := print("finished")
	expect("all counted good at first", 10, TaskDone)
	good(third, 3)
	expect("one bad on each", 9, TaskActive)
	if err := st.SetJobGood(ctx, third, 5, nil); !errors.Is(err, ErrGoodPieces) {
		t.Fatalf("more good than on the plate: %v", err)
	}
	// A stopped print counts nothing unless a person saves some pieces.
	stopped := print("canceled")
	expect("stopped", 9, TaskActive)
	good(stopped, 1)
	expect("one saved", 10, TaskDone)
	good(stopped, 0)
	// A whole plate found bad takes back only its good pieces, and the undo returns them.
	if err := st.RejectJob(ctx, third, "bad", time.Now()); err != nil {
		t.Fatal(err)
	}
	expect("rejected", 6, TaskActive)
	if err := st.SetJobGood(ctx, third, 4, nil); !errors.Is(err, ErrJobRejected) {
		t.Fatalf("good pieces of a rejected print: %v", err)
	}
	if err := st.UnrejectJob(ctx, third); err != nil {
		t.Fatal(err)
	}
	expect("undone", 9, TaskActive)
	fourth := print("finished")
	expect("surplus is kept", 13, TaskDone)
	// The printer says later that it did not finish after all.
	if err := st.CorrectEstimatedEnd(ctx, fourth, "failed"); err != nil {
		t.Fatal(err)
	}
	expect("corrected", 9, TaskActive)
	good(fourth, 1)
	expect("one saved of the failed one", 10, TaskDone)
	if prints, err := st.PlatePrints(ctx, tk.ID, 1); err != nil || len(prints) != 3 || prints[0].Pieces != 4 || prints[0].Good != 3 {
		t.Fatalf("prints %+v %v", prints, err)
	}
}

// The prints of an ordinary task still count one each.
func TestGoodPiecesOnlySerial(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Paper", Kind: ProjectPermanent}
	if err := st.CreateProject(ctx, p, func(int64) string { return "paper" }); err != nil {
		t.Fatal(err)
	}
	tk := &Task{ProjectID: p.ID, Sets: 2, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 2}}}
	if err := st.CreateTask(ctx, tk); err != nil {
		t.Fatal(err)
	}
	j := &Job{PrinterID: "x", StartedAt: time.Now(), TaskID: tk.ID, TaskPlate: 1}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.TaskPrinting(ctx); n[tk.ID][1] != 1 {
		t.Fatalf("printing %v", n)
	}
	_ = st.EndJob(ctx, j.ID, "finished", "", time.Now())
	if err := st.CountTaskJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJobGood(ctx, j.ID, 1, nil); !errors.Is(err, ErrNotSerial) {
		t.Fatalf("good pieces of an ordinary print: %v", err)
	}
	if got, _ := st.GetTask(ctx, tk.ID); got.Plates[0].Done != 1 || got.Status != TaskActive {
		t.Fatalf("task %+v", got)
	}
}
