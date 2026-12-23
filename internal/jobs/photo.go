package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Snapshotter takes one picture with a printer's camera now (JPEG).
type Snapshotter func(ctx context.Context, printerID string) ([]byte, time.Time, error)

// UseCamera turns on the photo at the end of every print: one full size
// camera picture per print, kept in <media>/photos/<project>/ (also after the
// project is deleted).
func (t *Tracker) UseCamera(fn Snapshotter) {
	t.mu.Lock()
	t.snap = fn
	t.mu.Unlock()
}

// photoDelay: after the end the printer parks the head and moves the bed.
// Only for prints that did not end well: a finished one is taken on its last layer.
var photoDelay = 15 * time.Second

// PhotosDir is the folder of the end-of-print photos inside the media folder.
const PhotosDir = "photos"

// endPhoto takes the photo of a print that has just ended (failed or
// canceled, or finished without a photo on its last layer).
func (t *Tracker) endPhoto(ctx context.Context, j store.Job, label string, ended time.Time) {
	t.photo(ctx, j, label, ended, photoDelay, "camera at the print end")
}

// lastLayerPhoto: the photo of a print that ends well is taken when its last
// layer starts, not after the end: a person called by the finish chime may
// already be taking the print off the plate by then. The head may be in the
// picture; the print is all there. For the first seconds of a print the
// printer may still report the last layer of the print before, so the photo
// waits until an earlier layer of this print was seen.
func (t *Tracker) lastLayerPhoto(ctx context.Context, st printer.Status) {
	if st.State != printer.StatePrinting || st.TotalLayers < 2 {
		return
	}
	t.mu.Lock()
	if st.Layer < st.TotalLayers {
		if t.earlier == nil {
			t.earlier = map[string]bool{}
		}
		t.earlier[st.ID] = true
		t.mu.Unlock()
		return
	}
	if t.snap == nil || t.opts.MediaDir == "" || t.lastShot[st.ID] || !t.earlier[st.ID] {
		t.mu.Unlock()
		return
	}
	if t.lastShot == nil {
		t.lastShot = map[string]bool{}
	}
	t.lastShot[st.ID] = true
	t.mu.Unlock()
	j, err := t.store.OpenJob(ctx, st.ID)
	if err != nil || j == nil {
		return
	}
	t.log.Info("last layer: photo of the print", "printer", st.ID, "job", j.ID, "layer", st.Layer)
	go t.photo(ctx, *j, st.Label, time.Now(), 0, "camera on the last layer")
}

// photo takes one camera picture of a print after delay and keeps it.
func (t *Tracker) photo(ctx context.Context, j store.Job, label string, at time.Time, delay time.Duration, source string) {
	t.mu.Lock()
	snap := t.snap
	t.mu.Unlock()
	if snap == nil || t.opts.MediaDir == "" {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(delay):
	}
	defer power.Begin("photo of the print " + j.Name)()

	var jpeg []byte
	var err error
	for try := 0; try < 2; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
		if jpeg, _, err = snap(ctx, j.PrinterID); err == nil {
			break
		}
	}
	if err != nil {
		t.log.Warn("photo of the print not taken", "printer", j.PrinterID, "job", j.ID, "source", source, "err", err)
		return
	}
	t.keepPicture(ctx, j, label, at, jpeg, ".jpg", "photo", source)
}

// slicedPicture keeps the picture of the sliced print the person confirmed,
// next to the end photo (what was sliced against what was printed).
func (t *Tracker) slicedPicture(ctx context.Context, j store.Job, label string, png []byte) {
	if t.opts.MediaDir == "" {
		return
	}
	t.keepPicture(ctx, j, label, j.StartedAt, png, "_sliced.png", "sliced", "the sliced print, confirmed at the start")
}

// keepPicture writes a picture of a print into the photos folder of its
// project and records it as media of the job.
func (t *Tracker) keepPicture(ctx context.Context, j store.Job, label string, at time.Time, data []byte, ext, kind, source string) {
	dir := filepath.Join(t.opts.MediaDir, PhotosDir, t.photoFolder(ctx, j))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.log.Error("print picture", "kind", kind, "err", err)
		return
	}
	name := storage.SafeName(j.Name)
	if len(name) > 60 {
		name = name[:60]
	}
	base := fmt.Sprintf("%s_printer%s_job%d_%s", at.Local().Format("2006-01-02_1504"), storage.SafeName(label), j.ID, name)
	file := filepath.Join(dir, base+ext)
	for n := 2; ; n++ { // never overwrite an earlier picture
		if _, err := os.Stat(file); os.IsNotExist(err) {
			break
		}
		file = filepath.Join(dir, fmt.Sprintf("%s_%d%s", base, n, ext))
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.log.Error("print picture", "kind", kind, "err", err)
		return
	}
	m := &store.Media{PrinterID: j.PrinterID, JobID: j.ID, Kind: kind, Name: filepath.Base(file),
		Source: source, Path: file, Size: int64(len(data)), CreatedAt: time.Now()}
	if err := t.store.AddMedia(ctx, m); err != nil {
		t.log.Error("print picture record", "kind", kind, "err", err)
	}
	t.log.Info("print picture kept", "kind", kind, "printer", j.PrinterID, "job", j.ID, "file", file, "bytes", len(data))
}

// photoFolder names the folder of a print's photos: the project (code and
// name, also of a deleted project), else "direct" for prints the farm did not
// send.
func (t *Tracker) photoFolder(ctx context.Context, j store.Job) string {
	if j.ProjectID <= 0 {
		return "direct"
	}
	code, name := store.ProjectCode(j.ProjectID), ""
	if p, err := t.store.GetProject(ctx, j.ProjectID); err == nil && p != nil {
		name = p.Name
	} else if list, err := t.store.DeletedProjects(ctx); err == nil {
		for _, d := range list {
			if d.ProjectID == j.ProjectID {
				name = d.Name
				break
			}
		}
	}
	if name == "" {
		return code
	}
	return storage.SafeName(code + "_" + name)
}
