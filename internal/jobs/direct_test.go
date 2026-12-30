package jobs

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"math/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// tailPrinter can send the end of a file; sent counts the bytes.
type tailPrinter struct {
	*fakePrinter
	sent    int64
	noParts bool // sends the whole file whatever is asked for
}

func (p *tailPrinter) DownloadFrom(_ context.Context, name string, off int64, w io.Writer) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.files[name]
	if !p.noParts {
		b = b[off:]
	}
	p.sent += int64(len(b))
	return io.Copy(w, bytes.NewReader(b))
}

// slicedFile is a print file as Bambu Studio writes it: the G-code first, the
// estimates after it.
func slicedFile(t *testing.T, gcodeBytes int) []byte {
	t.Helper()
	noise := make([]byte, gcodeBytes)
	rand.New(rand.NewSource(1)).Read(noise)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range []struct {
		name string
		body []byte
	}{
		{"Metadata/plate_2.gcode", noise},
		{"Metadata/slice_info.config", []byte(`<config><plate><metadata key="index" value="2"/><metadata key="prediction" value="12590"/>
			<filament id="1" type="PLA" color="#B9E972" used_m="26.85" used_g="80.07"/>
			<filament id="3" type="PLA" color="#000000" used_m="1.00" used_g="3.00"/></plate></config>`)},
	} {
		w, err := z.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func directFarm(t *testing.T, fp printer.Driver) (*store.Store, *hub.Hub, context.Context) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	sm := storage.New(log, h)
	sm.Add(fp)
	ctx, cancel := context.WithCancel(context.Background())
	tr := New(log, h, st, sm, Options{MediaDir: t.TempDir(), DeleteFile: true, Delay: 10 * time.Millisecond})
	done := make(chan struct{})
	go func() { tr.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; time.Sleep(50 * time.Millisecond); st.Close() })
	time.Sleep(20 * time.Millisecond)
	return st, h, ctx
}

func directStatus() printer.Status {
	return printer.Status{ID: "p1", Online: true, State: printer.StateIdle, File: "/data/Metadata/plate_2.gcode",
		PrintPlate: 2, PrintSlots: []*printer.TrayRef{{Unit: 0, Slot: 1}, nil, nil},
		Extruders: []printer.Extruder{{NozzleDiameter: 0.4, NozzleType: "HS01"}},
		Trays: []printer.Tray{
			{Unit: 0, Slot: 0, Type: "PLA", Color: "B9E972"},
			{Unit: 0, Slot: 1, Type: "PLA", Color: "B9E972", SpoolUUID: "CHIP"},
			{Unit: 0, Slot: 2, Type: "PLA", Color: "000000"},
		}}
}

func usage(t *testing.T, st *store.Store, ctx context.Context) *store.JobUsage {
	t.Helper()
	u, err := st.JobUsageOf(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestDirectPrintFilament(t *testing.T) {
	for _, noParts := range []bool{false, true} {
		file := slicedFile(t, 3<<20)
		fp := &tailPrinter{fakePrinter: &fakePrinter{files: map[string][]byte{"/case.gcode.3mf": file}}, noParts: noParts}
		st, h, ctx := directFarm(t, fp)
		s := directStatus()
		h.UpdateStatus(s)
		s.State, s.Job = printer.StatePrinting, "case"
		h.UpdateStatus(s)
		waitFor(t, func() bool { u := usage(t, st, ctx); return u != nil && len(u.Filaments) == 2 })
		u := usage(t, st, ctx)
		if u.Plate != 2 || u.EstTimeS != 12590 {
			t.Errorf("plate %d, time %d", u.Plate, u.EstTimeS)
		}
		if a := u.Filaments[0]; a.EstG != 80.07 || a.Slot != 1 || a.Unit != 0 || a.Spool != "CHIP" || a.NozzleDiameter != 0.4 {
			t.Errorf("filament 1: %+v", a) // the slot the printer names, not the look-alike
		}
		if b := u.Filaments[1]; b.Filament != 3 || b.Slot != 2 || b.LoadedColor != "000000" {
			t.Errorf("filament 3: %+v", b) // no slot named: the only black one
		}
		if !noParts && fp.sent > tailBytes {
			t.Errorf("%d bytes read of %d", fp.sent, len(file))
		}
		s.State, s.Progress = printer.StateFinished, 100
		h.UpdateStatus(s)
		waitFor(t, func() bool { return usage(t, st, ctx).Filaments[0].UsedG == 80.07 })
	}
}

// The file cannot be read while it prints: it is read before it is deleted,
// and a stopped print counts what was printed.
func TestDirectPrintReadAfterEnd(t *testing.T) {
	fp := &tailPrinter{fakePrinter: &fakePrinter{files: map[string][]byte{}}}
	st, h, ctx := directFarm(t, fp)
	s := directStatus()
	h.UpdateStatus(s)
	s.State, s.Job, s.Progress = printer.StatePrinting, "case", 50
	h.UpdateStatus(s)
	waitFor(t, func() bool { j, _ := st.OpenJob(ctx, "p1"); return j != nil })
	time.Sleep(100 * time.Millisecond) // the first try finds nothing
	fp.mu.Lock()
	fp.files["/case.gcode.3mf"] = slicedFile(t, 1000)
	fp.mu.Unlock()
	s.State = printer.StateFailed
	h.UpdateStatus(s)
	waitFor(t, func() bool { u := usage(t, st, ctx); return len(u.Filaments) == 2 && u.Filaments[0].UsedG > 0 })
	if a := usage(t, st, ctx).Filaments[0]; a.UsedG < 40 || a.UsedG > 40.1 || a.UsedSource != store.UsedSlicerPartial || a.Slot != 1 {
		t.Errorf("filament 1: %+v", a)
	}
}

// The server was off when the print began, and goes off again before it ends.
func TestDirectPrintServerOff(t *testing.T) {
	file := slicedFile(t, 1<<20)
	db := filepath.Join(t.TempDir(), "farm.db")
	fp := &tailPrinter{fakePrinter: &fakePrinter{files: map[string][]byte{"/case.gcode.3mf": file}}}
	run := func(check func(*store.Store, *hub.Hub, context.Context)) {
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		st, err := store.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		h := hub.New(log, st)
		h.Register(printer.Config{ID: "p1"})
		sm := storage.New(log, h)
		sm.Add(fp)
		ctx, cancel := context.WithCancel(context.Background())
		tr := New(log, h, st, sm, Options{MediaDir: t.TempDir(), DeleteFile: true, Delay: 10 * time.Millisecond})
		done := make(chan struct{})
		go func() { tr.Run(ctx); close(done) }()
		time.Sleep(20 * time.Millisecond)
		check(st, h, context.Background())
		cancel()
		<-done
		time.Sleep(50 * time.Millisecond)
		st.Close()
	}
	s := directStatus()
	s.State, s.Job, s.Progress, s.RemainingMin = printer.StatePrinting, "case", 50, 105
	var began time.Time
	run(func(st *store.Store, h *hub.Hub, ctx context.Context) {
		h.UpdateStatus(s)
		waitFor(t, func() bool { u := usage(t, st, ctx); return u != nil && len(u.Filaments) == 2 })
		j, _ := st.GetJob(ctx, 1)
		began = time.Now().Add(-(12590*time.Second - 105*time.Minute))
		if !j.StartUnseen || !j.StartEstimated || j.StartedAt.Sub(began).Abs() > 5*time.Second {
			t.Errorf("job %+v, want start %v", j, began)
		}
	})
	s.State, s.Progress, s.RemainingMin = printer.StateFinished, 100, 0
	run(func(st *store.Store, h *hub.Hub, ctx context.Context) {
		h.UpdateStatus(s)
		waitFor(t, func() bool { u := usage(t, st, ctx); return u.Result == "finished" && u.Filaments[0].UsedG == 80.07 })
		// The mark is written after the result.
		waitFor(t, func() bool { j, _ := st.GetJob(ctx, 1); return j.EndUnseen })
		j, _ := st.GetJob(ctx, 1)
		if j.StartedAt.Sub(began).Abs() > 5*time.Second {
			t.Errorf("job %+v", j)
		}
	})
}

// The print ended while the server was off and the next one runs already.
func TestNextPrintWhileServerOff(t *testing.T) {
	fp := &tailPrinter{fakePrinter: &fakePrinter{files: map[string][]byte{"/next.gcode.3mf": slicedFile(t, 1000)}}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now()
	start, stop := now.Add(-10*time.Hour), now.Add(-9*time.Hour)
	j := &store.Job{PrinterID: "p1", Name: "case", StartedAt: start, Source: store.SourceDirect}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJobPlan(ctx, j.ID, store.JobPlan{EstTimeS: 3 * 3600, Filaments: []store.JobFilament{{Filament: 1, Type: "PLA", EstG: 50, EstM: 10}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddServerRuns(ctx, []store.ServerRun{{Start: start.Add(-time.Hour), Seen: stop}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertEvent(ctx, printer.Event{PrinterID: "p1", Time: stop, Kind: "offline"}); err != nil {
		t.Fatal(err)
	}
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	sm := storage.New(log, h)
	sm.Add(fp)
	tr := New(log, h, st, sm, Options{MediaDir: t.TempDir(), Delay: time.Hour})
	tr.runStart = now
	s := directStatus()
	// Klipper's own count is of the print that runs now, not of the one before.
	s.State, s.Job, s.Progress, s.ElapsedS, s.FilamentUsedMM = printer.StatePrinting, "next", 50, 3600, 5000
	h.UpdateStatus(s)
	cur, _ := h.Get("p1")
	tr.sync(ctx, cur)
	old, _ := st.GetJob(ctx, j.ID)
	u, _ := st.JobUsageOf(ctx, j.ID)
	if old.Result != "finished" || !old.EndEstimated || u.Filaments[0].UsedG != 50 || u.Filaments[0].UsedSource != store.UsedSlicer {
		t.Errorf("print before: %+v %+v", old, u.Filaments)
	}
	open, _ := st.OpenJob(ctx, "p1")
	if open == nil || open.Name != "next" || !open.StartEstimated || open.StartedAt.Sub(now.Add(-time.Hour)).Abs() > 5*time.Second {
		t.Errorf("print now: %+v", open)
	}
	if x, _ := h.Get("p1"); x.BedJob != nil {
		t.Errorf("the bed is not free of the old print: %+v", x.BedJob)
	}
}
