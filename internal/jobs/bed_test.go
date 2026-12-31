package jobs

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// "Bed is clear" pressed with the print still there: when the printer sees it
// later the last print is on the bed again, and can be confirmed once more.
func TestStillOnBed(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	tr := New(log, h, st, storage.New(log, h), Options{MediaDir: dir})
	ctx := context.Background()
	bed := func() *printer.BedJob { s, _ := h.Get("p1"); return s.BedJob }

	tr.StillOnBed(ctx, "p1") // nothing was ever printed: nothing to take back
	if bed() != nil {
		t.Fatalf("no print, bed job %+v", bed())
	}
	j := &store.Job{PrinterID: "p1", Name: "part", StartedAt: time.Now().Add(-time.Hour)}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := st.EndJob(ctx, j.ID, "finished", "", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	tr.StillOnBed(ctx, "p1")
	if b := bed(); b == nil || b.JobID != j.ID || b.Name != "part" || b.Result != "finished" {
		t.Fatalf("bed job %+v", b)
	}
	if list, err := st.BedJobs(ctx); err != nil || len(list) != 1 {
		t.Errorf("not kept over a restart: %v %v", list, err)
	}
	if err := tr.BedClear(ctx, "p1", "", false, nil, nil); err != nil || bed() != nil {
		t.Errorf("confirmed again: %v, bed job %+v", err, bed())
	}
}
