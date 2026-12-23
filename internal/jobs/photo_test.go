package jobs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Every end of a print keeps one photo in the project's folder; a project
// printed again gets a second photo, also after the project is deleted.
func TestEndPhoto(t *testing.T) {
	photoDelay = 0
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	media := filepath.Join(dir, "media")
	tr := New(log, h, st, storage.New(log, h), Options{MediaDir: media})
	tr.UseCamera(func(context.Context, string) ([]byte, time.Time, error) {
		return []byte("\xff\xd8jpeg"), time.Now(), nil
	})
	ctx := context.Background()

	p := &store.Project{Name: "Chuck Slim", Kind: "permanent"}
	if err := st.CreateProject(ctx, p, func(id int64) string { return "chuck" }); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 9, 8, 49, 0, 0, time.Local)
	for i := 0; i < 2; i++ {
		j := &store.Job{PrinterID: "p1", Name: "P_b_plate1", StartedAt: at.Add(-time.Hour), ProjectID: p.ID}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err := st.DeleteProject(ctx, p.ID, "manual"); err != nil {
				t.Fatal(err)
			}
		}
		tr.endPhoto(ctx, *j, "2", at)
		list, err := st.ListMedia(ctx, "p1", j.ID, 10)
		if err != nil || len(list) != 1 || list[0].Kind != "photo" {
			t.Fatalf("media of job %d: %+v %v", j.ID, list, err)
		}
	}
	folder := filepath.Join(media, PhotosDir, storage.SafeName(store.ProjectCode(p.ID)+"_Chuck Slim"))
	files, _ := os.ReadDir(folder)
	if len(files) != 2 {
		t.Fatalf("photos in %s: %d", folder, len(files))
	}

	direct := &store.Job{PrinterID: "p1", Name: "x", StartedAt: at}
	if err := st.StartJob(ctx, direct); err != nil {
		t.Fatal(err)
	}
	tr.endPhoto(ctx, *direct, "2", at)
	if files, _ := os.ReadDir(filepath.Join(media, PhotosDir, "direct")); len(files) != 1 {
		t.Fatalf("direct photos: %d", len(files))
	}
}

// A print is photographed once when its last layer starts; earlier layers
// and repeated reports of the last layer take no photo.
func TestLastLayerPhoto(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	tr := New(log, h, st, storage.New(log, h), Options{MediaDir: filepath.Join(dir, "media")})
	shots := make(chan struct{}, 4)
	tr.UseCamera(func(context.Context, string) ([]byte, time.Time, error) {
		shots <- struct{}{}
		return []byte("\xff\xd8jpeg"), time.Now(), nil
	})
	ctx := context.Background()
	j := &store.Job{PrinterID: "p1", Name: "x", StartedAt: time.Now()}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	// The first reports of a print may still carry the last layer of the print before.
	s := printer.Status{ID: "p1", Label: "2", State: printer.StatePrinting, Layer: 100, TotalLayers: 100}
	tr.lastLayerPhoto(ctx, s)
	if tr.lastShot["p1"] {
		t.Fatal("photo taken on the layer of the print before")
	}
	s.Layer = 99
	tr.lastLayerPhoto(ctx, s)
	s.Layer = 100
	tr.lastLayerPhoto(ctx, s)
	tr.lastLayerPhoto(ctx, s)
	select {
	case <-shots:
	case <-time.After(5 * time.Second):
		t.Fatal("no photo on the last layer")
	}
	time.Sleep(200 * time.Millisecond)
	if len(shots) != 0 {
		t.Fatalf("%d extra photos", len(shots))
	}
	if !tr.lastShot["p1"] {
		t.Fatal("last layer photo not marked")
	}
}
