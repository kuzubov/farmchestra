package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// A print sent from a slicer or started at the printer comes without a plan:
// how much filament it takes is in its print file on the printer, and the
// printer says which slots it feeds from. The farm reads the end of that file
// (the slicers write the estimates there) soon after the start, again later
// when that fails, and for the last time before the file is deleted.

const (
	// tailBytes is how much of the end of a print file is read. The list of
	// contents and the estimates of a 3MF take a few KB; the settings at the
	// end of Orca and Creality G-code up to about 100 KB.
	tailBytes = 512 << 10
	// directTries is how often the file is tried while it prints: at the
	// start and 1, 2, 4 and 8 minutes after the try before.
	directTries = 5
	// sameColor is how close (CIEDE2000) a spool must be to a colour of the
	// file to be taken for it when the printer does not name the slot.
	sameColor = 10.0
)

// directRead is a print whose file is still to be read.
type directRead struct {
	job     store.Job
	st      printer.Status // the printer at the start: what was in the slots
	tries   int
	last    time.Time
	reading bool
}

// watchDirect begins reading the file of a print the farm did not send.
func (t *Tracker) watchDirect(j *store.Job, st *printer.Status) {
	if j.Source != store.SourceDirect || t.sm == nil {
		return
	}
	t.mu.Lock()
	if t.direct == nil {
		t.direct = map[int64]*directRead{}
	}
	if t.direct[j.ID] == nil {
		t.direct[j.ID] = &directRead{job: *j, st: *st}
	}
	t.mu.Unlock()
	if t.ctx != nil {
		t.readDirects(t.ctx)
	}
}

// readDirects tries the files that are due, each in its own goroutine.
func (t *Tracker) readDirects(ctx context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, d := range t.direct {
		if d.reading || d.tries >= directTries || d.tries > 0 && time.Since(d.last) < time.Minute<<(d.tries-1) {
			continue
		}
		d.reading = true
		d.tries++
		go func() {
			err := t.readDirect(ctx, d.job, d.st)
			t.mu.Lock()
			defer t.mu.Unlock()
			d.reading, d.last = false, time.Now()
			if err == nil {
				delete(t.direct, d.job.ID)
				return
			}
			t.log.Info("print file not read yet", "printer", d.job.PrinterID, "job", d.job.ID, "try", d.tries, "err", err)
		}()
	}
}

// lastDirectRead reads the file of a print that is over, if that was not done
// while it printed: after this it may be deleted.
func (t *Tracker) lastDirectRead(ctx context.Context, j *store.Job) {
	if j.Source != store.SourceDirect {
		return
	}
	t.mu.Lock()
	var st printer.Status // not known what was in the slots
	if now, ok := t.hub.Get(j.PrinterID); ok && now.Online && !busy(now.State) && j.Name != "" && now.Job == j.Name {
		st = now // ended while the server was off, nothing printed since
	}
	if d := t.direct[j.ID]; d != nil {
		st = d.st
		d.tries = directTries // no more tries on their own
	}
	t.mu.Unlock()
	if err := t.readDirect(ctx, *j, st); err != nil {
		t.log.Warn("filament of a print not sent by the farm is not known", "printer", j.PrinterID, "job", j.ID, "err", err)
	}
	t.mu.Lock()
	delete(t.direct, j.ID)
	t.mu.Unlock()
}

// readDirect reads the print file of a job and stores what it uses. It does
// nothing when that is known already.
func (t *Tracker) readDirect(ctx context.Context, j store.Job, st printer.Status) error {
	u, err := t.store.JobUsageOf(ctx, j.ID)
	if err != nil {
		return err
	}
	if u == nil || len(u.Filaments) > 0 {
		return nil
	}
	files, err := t.sm.Tree(ctx, j.PrinterID, "/")
	if err != nil {
		return err
	}
	f := matchPrintFile(files, j.File, j.Name)
	if f == nil {
		return errors.New("print file not found on the printer")
	}
	if !j.EndedAt.IsZero() {
		if why := t.inUse(ctx, &j, *f); why != "" {
			return errors.New(why) // maybe not the file that was printed
		}
	}
	tail, err := t.sm.ReadTail(ctx, j.PrinterID, *f, tailBytes)
	if err != nil {
		return err
	}
	m, ok := projects.ReadTail(tail, f.Size, f.Name)
	if !ok && int64(len(tail)) < f.Size { // not where it usually is
		if tail, err = t.sm.ReadTail(ctx, j.PrinterID, *f, f.Size); err != nil {
			return err
		}
		m, ok = projects.ReadTail(tail, f.Size, f.Name)
	}
	if !ok {
		return errors.New("the print file does not say how much filament it uses")
	}
	plan, err := directPlan(m, st, j.File)
	if err != nil {
		return err
	}

	if j.StartUnseen { // first: the parts of the print begin with it
		if cur, ok := t.hub.Get(j.PrinterID); ok && cur.Online && sameJob(&j, cur) && busy(cur.State) {
			t.estimateStart(ctx, &j, cur, time.Now(), plan.EstTimeS)
		}
	}
	t.usageMu.Lock()
	defer t.usageMu.Unlock()
	if err := t.store.SetJobEstimate(ctx, j.ID, plan); err != nil {
		return err
	}
	var g float64
	for _, x := range plan.Filaments {
		g += x.EstG
	}
	t.log.Info("print file read", "printer", j.PrinterID, "job", j.ID, "file", f.Name, "read_bytes", len(tail), "of", f.Size,
		"plate", plan.Plate, "est_g", g, "filaments", len(plan.Filaments))
	// The print may be over by now: its outcome was stored without filaments.
	now, err := t.store.GetJob(ctx, j.ID)
	if err != nil {
		return err
	}
	if now.EndedAt.IsZero() {
		t.hub.SetJobPlate(j.PrinterID, jobPlate(plan.Plate, ""))
		return nil
	}
	if u, err = t.store.JobUsageOf(ctx, j.ID); err != nil || u == nil {
		return err
	}
	used := usedFilament(u.Filaments, now.Result, u.PrinterUsedM, u.EndProgress)
	for i := range used {
		used[i].RemainEndG, used[i].RemainEndPct = -1, -1
	}
	return t.store.SetJobOutcome(ctx, j.ID, u.PrinterTimeS, u.PrinterUsedM, u.EndProgress, used)
}

// estimateStart works out when a print found running began and stores it. estS
// is the slicer's time (0 = not known yet).
func (t *Tracker) estimateStart(ctx context.Context, j *store.Job, st printer.Status, now time.Time, estS int) {
	ago := elapsed(st, estS)
	if ago <= 0 {
		return
	}
	at := now.Add(-ago)
	// Not before the print before it ended.
	if list, err := t.store.ListJobs(ctx, j.PrinterID, 5); err == nil {
		for _, o := range list {
			if o.ID < j.ID && !o.EndUnseen && o.EndedAt.After(at) && o.EndedAt.Before(now) {
				at = o.EndedAt
			}
		}
	}
	if err := t.store.SetJobStart(ctx, j.ID, at); err != nil {
		t.log.Error("job start", "job", j.ID, "err", err)
		return
	}
	j.StartedAt, j.StartEstimated = at, true
	t.log.Info("print began while not seen: start worked out", "printer", j.PrinterID, "job", j.ID, "started", at.Local().Format("2006-01-02 15:04"))
}

// elapsed is how long a print has been running by what the printer says; 0
// when it does not tell. Checked on six prints of an H2S and an H2D: the
// slicer's time less the time left puts the start 2 to 12 minutes too late
// (heating and levelling are not in it), never too early.
func elapsed(st printer.Status, estS int) time.Duration {
	if st.ElapsedS > 0 {
		return time.Duration(st.ElapsedS) * time.Second
	}
	left := time.Duration(st.RemainingMin) * time.Minute
	if left <= 0 { // not told, or not yet
		return 0
	}
	if estS > 0 {
		return max(time.Duration(estS)*time.Second-left, 0)
	}
	if st.Progress < 3 || st.Progress > 97 {
		return 0
	}
	return left * time.Duration(st.Progress) / time.Duration(100-st.Progress)
}

// directPlan is what a print file says of the plate being printed, with the
// slots of the printer at the start.
func directPlan(m projects.Meta, st printer.Status, file string) (store.JobPlan, error) {
	plan := store.JobPlan{EstTimeS: m.TimeS, Slicer: m.App, MachinePreset: m.PrinterID, ProcessPreset: m.PrintProfile,
		LayerHeight: m.LayerHeight, SliceBed: m.BedType}
	fils := m.Filaments
	if len(m.Plates) > 0 {
		p := platePrinted(m.Plates, st.PrintPlate, file)
		if p == nil {
			return plan, fmt.Errorf("the print file has %d plates and it is not known which one is printed", len(m.Plates))
		}
		plan.Plate, plan.EstTimeS, fils = p.Index, p.TimeS, p.Filaments
	}
	fils = slices.DeleteFunc(slices.Clone(fils), func(f projects.Filament) bool { return f.UsedG <= 0 })
	for _, f := range fils {
		jf := store.JobFilament{Filament: f.Slot, Type: f.Type, Color: f.Color, EstG: f.UsedG, EstM: f.UsedM,
			Unit: -2, Extruder: -1, UsedG: -1, UsedM: -1, Preset: f.Profile, RemainStartG: -1, RemainStartPct: -1,
			RemainEndG: -1, RemainEndPct: -1}
		tr := slotOf(f, st)
		if tr == nil && len(fils) == 1 { // one filament: the slot that feeds now
			for k := range st.Trays {
				if st.Trays[k].Active && !st.Trays[k].Empty {
					tr = &st.Trays[k]
				}
			}
		}
		if tr != nil {
			jf.FeedFrom(*tr)
		}
		if n := st.NozzleOf(jf.Extruder); n != nil {
			jf.NozzleDiameter, jf.NozzleType = n.NozzleDiameter, n.NozzleType
		}
		plan.Filaments = append(plan.Filaments, jf)
	}
	return plan, nil
}

// platePrinted is the plate being printed: the one the printer names, else the
// only one that was sliced; nil when that is not known.
func platePrinted(plates []projects.Plate, n int, file string) *projects.Plate {
	if n == 0 {
		_, _ = fmt.Sscanf(file[strings.LastIndex(file, "/")+1:], "plate_%d.gcode", &n)
	}
	var only *projects.Plate
	for i := range plates {
		p := &plates[i]
		if len(p.Filaments) == 0 {
			continue
		}
		if p.Index == n {
			return p
		}
		if only != nil {
			return nil
		}
		only = p
	}
	if n > 0 {
		return nil
	}
	return only
}

// slotOf is the slot a filament of the file is fed from: the one the printer
// names, else the only one with such a filament; nil when not known.
func slotOf(f projects.Filament, st printer.Status) *printer.Tray {
	if i := f.Slot - 1; i >= 0 && i < len(st.PrintSlots) && st.PrintSlots[i] != nil {
		r := st.PrintSlots[i]
		for k := range st.Trays {
			if t := &st.Trays[k]; t.Unit == r.Unit && t.ExtID == r.ExtID && (t.Slot == r.Slot || r.Unit < 0) {
				return t
			}
		}
	}
	if t, some := onlySlot(st, f.Type, f.Color, false); some {
		return t
	}
	// Slicers often know no see-through filament: the tint alone then tells.
	t, _ := onlySlot(st, f.Type, f.Color, true)
	return t
}

// onlySlot is the only slot with such a filament; some: there is one or more.
func onlySlot(st printer.Status, typ, color string, tint bool) (found *printer.Tray, some bool) {
	for k := range st.Trays {
		t := &st.Trays[k]
		if t.Empty || t.Color == "" || color == "" || !strings.EqualFold(t.Type, typ) {
			continue
		}
		have, want := t.Color, color
		if tint {
			have, want = colorlab.Solid(have), colorlab.Solid(want)
		}
		if colorlab.Distance(have, want) > sameColor {
			continue
		}
		if some {
			return nil, true
		}
		found, some = t, true
	}
	return found, some
}
