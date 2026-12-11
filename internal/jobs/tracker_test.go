package jobs

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// fakePrinter is an in-memory printer storage.
type fakePrinter struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (f *fakePrinter) ID() string                                    { return "p1" }
func (f *fakePrinter) Run(ctx context.Context, _ printer.Sink) error { <-ctx.Done(); return nil }

func (f *fakePrinter) entries(dir string) []printer.FileEntry {
	out := []printer.FileEntry{}
	for p, b := range f.files {
		if dir == "/" || strings.HasPrefix(p, dir+"/") {
			cat, prot := printer.Classify(p, false)
			out = append(out, printer.FileEntry{Path: p, Name: path.Base(p), Size: int64(len(b)), Category: cat, Protected: prot})
		}
	}
	return out
}

func (f *fakePrinter) ListFiles(_ context.Context, dir string) ([]printer.FileEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []printer.FileEntry
	for _, e := range f.entries(dir) {
		if path.Dir(e.Path) == path.Clean(dir) {
			out = append(out, e)
		}
	}
	return out, nil
}
func (f *fakePrinter) Tree(_ context.Context, dir string) ([]printer.FileEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.entries(dir), nil
}
func (f *fakePrinter) ScanStorage(context.Context) (printer.StorageUsage, error) {
	return printer.StorageUsage{Total: -1, Free: -1}, nil
}
func (f *fakePrinter) DeleteFiles(_ context.Context, paths []string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range paths {
		delete(f.files, p)
	}
	return len(paths), nil
}
func (f *fakePrinter) Download(_ context.Context, p string, w io.Writer) (int64, error) {
	f.mu.Lock()
	b := f.files[p]
	f.mu.Unlock()
	n, err := io.Copy(w, bytes.NewReader(b))
	return n, err
}

func TestPrintLifecycle(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})

	fp := &fakePrinter{files: map[string][]byte{
		"/part.gcode.3mf":        []byte("gcode"),
		"/other.gcode.3mf":       []byte("keep me"),
		"/ipcam/old.mp4":         []byte("old video"),
		"/ipcam/index":           []byte("1"),
		"/timelapse/growing.mp4": []byte("ab"),
	}}
	sm := storage.New(log, h)
	sm.Add(fp)
	media := filepath.Join(dir, "media")
	tr := New(log, h, st, sm, Options{MediaDir: media, CollectVideos: true, DeleteFile: true, Delay: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tr.Run(ctx)
	time.Sleep(20 * time.Millisecond)

	status := printer.Status{ID: "p1", Online: true, State: printer.StateIdle}
	h.UpdateStatus(status)
	status.State, status.Job = printer.StatePrinting, "part"
	h.UpdateStatus(status) // print_started: snapshot taken
	waitFor(t, func() bool { j, _ := st.OpenJob(ctx, "p1"); return j != nil })

	fp.mu.Lock() // the print records a new video and extends another one
	fp.files["/ipcam/new.mp4"] = []byte("new video")
	fp.files["/timelapse/growing.mp4"] = []byte("abcdef")
	fp.mu.Unlock()

	status.State = printer.StateFinished
	h.UpdateStatus(status) // print_finished: cleanup after the delay
	waitFor(t, func() bool {
		jobs, _ := st.ListJobs(ctx, "p1", 10)
		return len(jobs) == 1 && jobs[0].Cleanup != ""
	})

	jobs, _ := st.ListJobs(ctx, "p1", 10)
	j := jobs[0]
	if j.Result != "finished" || len(j.Media) != 2 {
		t.Fatalf("job: %+v", j)
	}
	if j.Source != store.SourceDirect { // the farm did not send it
		t.Errorf("source %q, want direct", j.Source)
	}
	for _, m := range j.Media {
		b, err := os.ReadFile(m.Path)
		if err != nil || int64(len(b)) != m.Size {
			t.Errorf("media %s: %v", m.Path, err)
		}
		if !strings.Contains(m.Path, "_job1_part") {
			t.Errorf("media folder: %s", m.Path)
		}
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	for _, gone := range []string{"/ipcam/new.mp4", "/timelapse/growing.mp4", "/part.gcode.3mf"} {
		if _, ok := fp.files[gone]; ok {
			t.Errorf("%s should be deleted from the printer", gone)
		}
	}
	for _, kept := range []string{"/ipcam/old.mp4", "/ipcam/index", "/other.gcode.3mf"} {
		if _, ok := fp.files[kept]; !ok {
			t.Errorf("%s must stay on the printer", kept)
		}
	}
	t.Log("cleanup:", j.Cleanup)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Prints whose start or end happened while the server did not see the printer
// are recorded when the printer is first seen.
func TestUnseenStartAndEnd(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// p2 has a job left open from before the server stopped.
	if err := st.StartJob(ctx, &store.Job{PrinterID: "p2", Name: "old", StartedAt: time.Now().Add(-time.Hour),
		Source: store.SourceDirect}); err != nil {
		t.Fatal(err)
	}
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	h.Register(printer.Config{ID: "p2"})
	sm := storage.New(log, h)
	tr := New(log, h, st, sm, Options{MediaDir: filepath.Join(dir, "media"), Delay: time.Hour})
	go tr.Run(ctx)
	time.Sleep(20 * time.Millisecond)

	// p1 is found printing: a job with an unseen start.
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StatePrinting, Job: "found"})
	waitFor(t, func() bool { j, _ := st.OpenJob(ctx, "p1"); return j != nil })
	j, _ := st.OpenJob(ctx, "p1")
	if j.Name != "found" || !j.StartUnseen || j.Source != store.SourceDirect {
		t.Fatalf("found job %+v", j)
	}
	// Further reports of the same print change nothing.
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StatePrinting, Job: "found", Progress: 50})
	// p2's old print finished while not seen: closed with the printer's result.
	h.UpdateStatus(printer.Status{ID: "p2", Online: true, State: printer.StateFinished, Job: "old"})
	waitFor(t, func() bool { // the end and then its mark are written
		jobs, _ := st.ListJobs(ctx, "p2", 1)
		return len(jobs) == 1 && jobs[0].EndUnseen
	})
	jobs, _ := st.ListJobs(ctx, "", 10)
	if len(jobs) != 2 {
		t.Fatalf("jobs %d, want 2", len(jobs))
	}
	for _, j := range jobs {
		if j.PrinterID == "p2" && (j.Result != "finished" || !j.EndUnseen || j.StartUnseen) {
			t.Errorf("p2 job %+v", j)
		}
	}
	// p1 drops off the network and comes back idle: the job is closed as unknown.
	h.UpdateStatus(printer.Status{ID: "p1", Online: false})
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StateIdle})
	waitFor(t, func() bool { g, _ := st.GetJob(ctx, j.ID); return g != nil && g.EndUnseen })
	got, _ := st.GetJob(ctx, j.ID)
	if got.Result != "unknown" || !got.EndUnseen {
		t.Errorf("p1 job after idle %+v", got)
	}
}

// The same plate sent again to a printer gets the same file name as the print
// before: a late cleanup of that print must not delete the new file.
func TestCleanupKeepsFileBeingSent(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	fp := &fakePrinter{files: map[string][]byte{"/part.gcode.3mf": []byte("new upload")}}
	sm := storage.New(log, h)
	sm.Add(fp)
	tr := New(log, h, st, sm, Options{DeleteFile: true, Delay: time.Hour})
	ctx := context.Background()
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StateIdle})

	old := &store.Job{PrinterID: "p1", Name: "part", File: "/part.gcode.3mf", StartedAt: time.Now().Add(-time.Hour)}
	if err := st.StartJob(ctx, old); err != nil {
		t.Fatal(err)
	}
	tr.Sending("p1", "part.gcode.3mf")
	if got := tr.deletePrintFile(ctx, old); !strings.Contains(got, "kept") {
		t.Fatalf("while sending: %q", got)
	}
	// The new print runs: still kept.
	tr.mu.Lock()
	delete(tr.sending, "p1")
	tr.mu.Unlock()
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StatePrinting, Job: "part", File: "part.gcode.3mf"})
	if got := tr.deletePrintFile(ctx, old); !strings.Contains(got, "kept") {
		t.Fatalf("while printing it: %q", got)
	}
	// Nothing uses it any more: deleted.
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StateIdle})
	if got := tr.deletePrintFile(ctx, old); !strings.Contains(got, "deleted") {
		t.Fatalf("idle: %q", got)
	}
}

// The queue starts the next plate before the cleanup of the print before: the
// printer refuses to delete print files while printing, so the file is left and
// deleted once the printer stops.
func TestCleanupLeavesFileUntilPrinterStops(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	fp := &fakePrinter{files: map[string][]byte{
		"/b.gcode.3mf": []byte("plate b"),
		"/c.gcode.3mf": []byte("plate c"),
	}}
	sm := storage.New(log, h)
	sm.Add(fp)
	tr := New(log, h, st, sm, Options{DeleteFile: true, Delay: time.Hour})
	ctx := context.Background()

	b := &store.Job{PrinterID: "p1", Name: "b", File: "/b.gcode.3mf", StartedAt: time.Now().Add(-2 * time.Hour)}
	if err := st.StartJob(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := st.EndJob(ctx, b.ID, "finished", "", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StatePrinting, Job: "c", File: "c.gcode.3mf"})
	if got := tr.deletePrintFile(ctx, b); got != waitNote {
		t.Fatalf("while printing the next plate: %q", got)
	}
	_ = st.SetJobCleanup(ctx, b.ID, waitNote)

	tr.deleteLeftFiles(ctx) // still printing: nothing happens
	time.Sleep(50 * time.Millisecond)
	if !fp.has("/b.gcode.3mf") {
		t.Fatal("deleted while printing")
	}

	h.UpdateStatus(printer.Status{ID: "p1", Online: true, State: printer.StateFinished, Job: "c", File: "c.gcode.3mf"})
	tr.deleteLeftFiles(ctx)
	waitFor(t, func() bool {
		left, _ := st.LeftFiles(ctx)
		return len(left) == 0
	})
	if fp.has("/b.gcode.3mf") {
		t.Fatal("left file not deleted after the printer stopped")
	}
	if !fp.has("/c.gcode.3mf") {
		t.Fatal("the other print file was deleted")
	}
	got, err := st.GetJob(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup != "print file b.gcode.3mf deleted" {
		t.Errorf("cleanup note %q", got.Cleanup)
	}
}

func (f *fakePrinter) has(p string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[p]
	return ok
}
