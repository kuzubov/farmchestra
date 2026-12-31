package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// A plate with T and X: the X is bad, only it is printed again, bad once
// more, then good.
func TestBadParts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Cutters", Kind: ProjectPermanent}
	if err := st.CreateProject(ctx, p, func(int64) string { return "cutters" }); err != nil {
		t.Fatal(err)
	}
	tk := &Task{ProjectID: p.ID, Sets: 1, Colors: ColorsOne, Plates: []TaskPlate{{Plate: 12, Copies: 1, Done: 1}, {Plate: 13, Copies: 1}}}
	if err := st.CreateTask(ctx, tk); err != nil {
		t.Fatal(err)
	}
	print := func(plate int) int64 {
		t.Helper()
		j := &Job{PrinterID: "p1", Name: "x", StartedAt: time.Now(), TaskID: tk.ID, TaskPlate: plate, ProjectID: p.ID}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if err := st.EndJob(ctx, j.ID, "finished", "", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := st.CountTaskJob(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	task := func(what, status string, plates ...[3]int) {
		t.Helper()
		got, err := st.GetTask(ctx, tk.ID)
		if err != nil || got.Status != status || len(got.Plates) != len(plates) {
			t.Fatalf("%s: %+v %v", what, got, err)
		}
		for i, w := range plates {
			if g := got.Plates[i]; g.Plate != w[0] || g.Copies != w[1] || g.Done != w[2] {
				t.Fatalf("%s: plate %+v, want %v", what, g, w)
			}
		}
	}
	x := func(job int64) *BadParts {
		return &BadParts{JobID: job, At: time.Now(), Reason: "layer shift", Parts: []PartRef{{Key: "glyph_0058", Label: "X"}}, Share: 0.5}
	}
	first := print(13)
	task("printed", TaskDone, [3]int{12, 1, 1}, [3]int{13, 1, 1})
	b := x(first)
	if err := st.MarkPartsBad(ctx, b, true); err != nil || b.Plate != 1013 {
		t.Fatalf("mark: %+v %v", b, err)
	}
	// The print itself still counts; the task is open for the X.
	task("X bad", TaskActive, [3]int{12, 1, 1}, [3]int{13, 1, 1}, [3]int{1013, 1, 0})
	if err := st.MarkPartsBad(ctx, x(first), true); !errors.Is(err, ErrPartsBad) {
		t.Fatalf("twice: %v", err)
	}
	ref, err := st.JobPlate(ctx, first)
	if err != nil || ref.Plate != 13 || ref.Only != nil {
		t.Fatalf("plate of the print %+v %v", ref, err)
	}
	again := print(1013)
	task("X printed", TaskDone, [3]int{12, 1, 1}, [3]int{13, 1, 1}, [3]int{1013, 1, 1})
	if ref, err := st.JobPlate(ctx, again); err != nil || ref.Plate != 13 || len(ref.Only) != 1 {
		t.Fatalf("plate of the second print %+v %v", ref, err)
	}
	if err := st.RejectJob(ctx, again, "bad again", time.Now()); err != nil {
		t.Fatal(err)
	}
	task("X bad again", TaskActive, [3]int{12, 1, 1}, [3]int{13, 1, 1}, [3]int{1013, 1, 0})
	// Taken back: a plate that was printed stays for its history.
	if _, err := st.UnmarkPartsBad(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	task("taken back", TaskDone, [3]int{12, 1, 1}, [3]int{13, 1, 1}, [3]int{1013, 0, 0})

	// Marked, then the whole print found bad: only the whole plate is printed again.
	b = x(first)
	if err := st.MarkPartsBad(ctx, b, true); err != nil || b.Plate != 1013 {
		t.Fatalf("same things, same plate: %+v %v", b, err)
	}
	other := &BadParts{JobID: first, At: time.Now(), Reason: "gone", Parts: []PartRef{{Key: "a", Label: "a"}}, Share: 0.1}
	if err := st.MarkPartsBad(ctx, other, true); err != nil || other.Plate != 2013 {
		t.Fatalf("other things: %+v %v", other, err)
	}
	if err := st.RejectJob(ctx, first, "all bad", time.Now()); err != nil {
		t.Fatal(err)
	}
	task("all bad", TaskActive, [3]int{12, 1, 1}, [3]int{13, 1, 0}, [3]int{1013, 0, 0})
	if err := st.MarkPartsBad(ctx, x(first), true); !errors.Is(err, ErrJobRejected) {
		t.Fatalf("on a rejected print: %v", err)
	}
	// Without printing again it is only recorded.
	b = x(print(13))
	if err := st.MarkPartsBad(ctx, b, false); err != nil || b.Plate != 0 {
		t.Fatalf("no reprint: %+v %v", b, err)
	}
	task("recorded", TaskDone, [3]int{12, 1, 1}, [3]int{13, 1, 1}, [3]int{1013, 0, 0})
	q, err := st.QualityJobs(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || q[len(q)-1].BadShare != 0.5 || q[len(q)-1].BadPartsReason != "layer shift" {
		t.Fatalf("report %+v %v", q[len(q)-1], err)
	}
}
