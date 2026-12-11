package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// The colour rule can change until a plate of the task is started.
func TestColourRuleFixedOnceStarted(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &store.Project{Name: "x", Kind: store.ProjectPermanent}
	if err := st.CreateProject(ctx, p, func(int64) string { return "x" }); err != nil {
		t.Fatal(err)
	}
	task := &store.Task{ProjectID: p.ID, Variant: "v", Sets: 1, Colors: store.ColorsFile,
		Plates: []store.TaskPlate{{Plate: 1, Copies: 2}}}
	if err := st.CreateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	q := &Queue{log: slog.New(slog.NewTextHandler(io.Discard, nil)), store: st}

	// Not started: the rule changes.
	if err := q.Update(ctx, task.ID, TaskInput{Colors: store.ColorsOne}); err != nil {
		t.Fatalf("before start: %v", err)
	}
	// A print of it started (it failed, but the plate was started).
	j := &store.Job{PrinterID: "p1", Name: "x", StartedAt: time.Now(), TaskID: task.ID, TaskPlate: 1}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := q.Update(ctx, task.ID, TaskInput{Colors: store.ColorsSame}); !errors.Is(err, ErrInput) {
		t.Fatalf("after start: %v", err)
	}
	// The name and notes still change while the rule stays.
	if err := q.Update(ctx, task.ID, TaskInput{Colors: store.ColorsOne, Notes: "n"}); err != nil {
		t.Fatalf("same rule: %v", err)
	}
	got, _ := st.GetTask(ctx, task.ID)
	if got.Colors != store.ColorsOne || got.Notes != "n" {
		t.Fatalf("task %+v", got)
	}
}
