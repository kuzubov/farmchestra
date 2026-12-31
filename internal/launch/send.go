package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/fleet"
	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/preview"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Expecter is told which project file a printer is about to start, so the
// job record can be linked to it (jobs.Tracker).
type Expecter interface {
	Expect(printerID string, l store.JobLink)
	// Sending tells that a file of this name is being written to the printer
	// now: the cleanup after an earlier print must not delete it.
	Sending(printerID, name string)
}

// PlateChecker finds out which build plate is on a printer (plates.Manager).
type PlateChecker interface {
	Read(ctx context.Context, printerID string) (*printer.PlateState, error)
}

// sent is the last print the farm sent to a printer, to send it again once
// when the printer refuses it for a wrong plate.
type sent struct {
	project *store.Project
	file    store.ProjectFile
	plate   int
	opt     Options
	at      time.Time
	retried bool
}

// Sender checks slicer projects against printers and sends them. The check
// uses the background slicing of the project (projects.Estimate); the print
// itself is sliced again from the project when it is sent, and that fresh
// file is uploaded and started (and deleted from the printer after the print).
type Sender struct {
	log      *slog.Logger
	hub      *hub.Hub
	fleet    *fleet.Fleet
	projects *projects.Manager
	jobs     Expecter
	plates   PlateChecker                                          // may be nil
	settings func(ctx context.Context, key string) (string, error) // may be nil
	held     func(ctx context.Context, printerID string) bool      // may be nil
	chips    func(ctx context.Context, printerID string)           // may be nil

	mu       sync.Mutex
	busy     map[string]bool      // printers receiving a file now (or holding a prepared print)
	last     map[string]*sent     // last print sent to each printer
	prepared map[string]*Prepared // prints waiting for confirmation, by id
}

// NewSender creates the sender.
func NewSender(log *slog.Logger, h *hub.Hub, fl *fleet.Fleet, pm *projects.Manager, jobs Expecter) *Sender {
	return &Sender{log: log, hub: h, fleet: fl, projects: pm, jobs: jobs, busy: map[string]bool{}, last: map[string]*sent{},
		prepared: map[string]*Prepared{}}
}

// UsePlates lets the sender check the build plate before a print.
func (s *Sender) UsePlates(p PlateChecker) { s.plates = p }

// UseChips lets the sender wait for the spool chip a printer is reading
// before a print is prepared.
func (s *Sender) UseChips(settle func(ctx context.Context, printerID string)) { s.chips = settle }

// Sending reports whether a print is being prepared for or sent to a printer.
func (s *Sender) Sending(printerID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[printerID]
}

// UseHold lets the sender ask whether a printer is held for service (may be
// nil: never held).
func (s *Sender) UseHold(held func(ctx context.Context, printerID string) bool) { s.held = held }

// UseSettings lets the sender read the farm's settings (the screen picture).
func (s *Sender) UseSettings(get func(ctx context.Context, key string) (string, error)) {
	s.settings = get
}

// ScreenPictureKey is the setting of the picture printers show for a print:
// "farm" (default: drawn by the farm in the colours of the loaded spools) or
// "slicer" (the print file goes as the slicer made it).
const ScreenPictureKey = "screen_picture"

// farmPicture tells whether the farm draws the printer's screen picture.
func (s *Sender) farmPicture(ctx context.Context) bool {
	if s.settings == nil {
		return true
	}
	v, _ := s.settings(ctx, ScreenPictureKey)
	return v != "slicer"
}

// ErrNotPrintable is returned when the check found problems.
var ErrNotPrintable = errors.New("the file cannot be printed on this printer now")

// ErrHeld: the printer is given to the operator for service and takes no print
// until the service is finished.
var ErrHeld = errors.New("the printer is in service: finish the service first")

func (s *Sender) farmModels() []string {
	var out []string
	seen := map[string]bool{}
	for _, st := range s.hub.Snapshot() {
		m := groups.ModelOf(st)
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// Check checks one slicer project against one printer, using its background
// slicing. plate 0 picks the only plate.
func (s *Sender) Check(f store.ProjectFile, printerID string, plate int, opt Options) (Result, error) {
	return s.check(f, printerID, plate, opt, false)
}

func (s *Sender) check(f store.ProjectFile, printerID string, plate int, opt Options, sending bool) (Result, error) {
	st, ok := s.hub.Get(printerID)
	if !ok {
		return Result{}, fmt.Errorf("printer %s not found", printerID)
	}
	var r Result
	// A project made for another printer model is switched to this one.
	state, outs, _ := s.projects.Estimate(f, groups.ModelOf(st))
	if state == nil || state.State != "done" {
		r = notReady(f, state, plate, st)
	} else {
		outs = copiesOf(outs, opt.Copies)
		if mix := projects.MetaOf(f).Mix; mix != nil && len(opt.Counts) > 0 {
			outs = countsOf(outs, mix, opt.Counts)
		}
		if len(opt.Parts) > 0 {
			outs = partOf(outs, opt.Share)
		}
		r = s.checkOutputs(outs, plate, st, opt)
	}
	if state != nil && state.Switch != nil {
		r.Switch = state.Switch
	}
	s.materials(f, st, &r)
	s.mu.Lock()
	if s.busy[printerID] && !sending {
		r.problem("sending", "A file is being sent to this printer right now.")
	}
	s.mu.Unlock()
	r.OK = len(r.Problems) == 0
	return r, nil
}

// materials finds the filament presets of the spools loaded and tells what
// stops a print with them; the switch to slice with, nil when every filament
// keeps the project's preset.
//
// A filament printed with another material (match "material") takes the
// preset of that material and must get one. A filament of the same material
// takes the preset of exactly the spool loaded (PLA Pure loaded, the project
// made with PLA Matte) when the farm knows it; when it does not, or that
// preset cannot be used, the project's own preset stays.
func (s *Sender) materials(f store.ProjectFile, st printer.Status, r *Result) *projects.Switch {
	var meta projects.Meta
	_ = json.Unmarshal(f.Meta, &meta)
	var sw *projects.Switch
	planned, noSwitch := false, ""
	plan := func() (*projects.Switch, string) {
		if !planned {
			planned = true
			if x := s.projects.MaterialSwitch(f, groups.ModelOf(st)); x.OK() {
				sw = &x
			} else {
				noSwitch = x.Text
			}
		}
		return sw, noSwitch
	}
	for i := range r.Filaments {
		fm := r.Filaments[i]
		if fm.Tray == nil || fm.Match == "none" {
			continue
		}
		var tray printer.Tray
		for _, t := range st.Trays {
			if t.Unit == fm.Tray.Unit && t.Slot == fm.Tray.Slot && t.ExtID == fm.Tray.ExtID {
				tray = t
			}
		}
		loaded := projects.Loaded{Type: tray.Type, Brand: tray.Brand, Name: s.projects.FilamentName(tray.ProfileID)}
		if fm.Match != "material" {
			s.spoolPreset(fm, meta, loaded, plan, r)
			continue
		}
		x, why := plan()
		if x == nil {
			r.problem("material", "Filament %d cannot be printed with %s: %s", fm.Slot, fm.TrayType, why)
			return nil
		}
		p, ok := projects.FilamentFor(s.projects.Presets(), x.Machine, loaded)
		if !ok {
			r.problem("material", "Filament %d: the farm has no OrcaSlicer preset of %s for %s: send the presets from OrcaSlicer.",
				fm.Slot, tray.Type, x.Machine)
			continue
		}
		if r.BedType != "" && !plateTakes(p, r.BedType) {
			r.problem("material", "Filament %d: %s cannot be printed on the build plate on the printer (%s).",
				fm.Slot, p.Name, r.PrinterPlate)
			continue
		}
		if r.BedType != "" && bedTooCold(r, fm.Slot, tray.Type+" "+p.Name, tray.Type, firstLayerBed(p, r.BedType), plateName(r.PrinterPlate)) {
			continue
		}
		if err := x.SetMaterial(fm.Slot, p); err != nil {
			r.problem("material", "Filament %d: %v", fm.Slot, err)
			continue
		}
		r.warn("material", "Filament %d is %s in the project: it prints with %s from %s (preset %s), sliced again for it.",
			fm.Slot, fm.Type, trayLabel(fm), fm.TrayName, p.Name)
	}
	r.OK = len(r.Problems) == 0
	if sw == nil || len(sw.Materials) == 0 {
		return nil
	}
	return sw
}

// spoolPreset puts the preset of the spool loaded for a filament of the
// project's material into the switch when it is another preset than the
// project's. Nothing stops the print: when the preset cannot be used the
// project's own stays, and the check says so.
func (s *Sender) spoolPreset(fm FilamentMatch, meta projects.Meta, loaded projects.Loaded, plan func() (*projects.Switch, string), r *Result) {
	if loaded.Name == "" && loaded.Brand == "" {
		return // the printer does not say which filament it is
	}
	if projects.SameFilament(meta, fm.Slot, loaded.Name) || projects.SameFilament(meta, fm.Slot, loaded.Brand) ||
		projects.SameFilament(meta, fm.Slot, "Bambu "+loaded.Brand) {
		return
	}
	project := ""
	if fm.Slot >= 1 && fm.Slot <= len(meta.Filaments) {
		project = meta.Filaments[fm.Slot-1].Profile
	}
	spool := loaded.Name
	if spool == "" {
		spool = loaded.Brand
	}
	keep := func(format string, a ...any) {
		r.warn("spool_preset", "Filament %d: %s is loaded in %s, the project has %s; %s",
			fm.Slot, spool, fm.TrayName, project, fmt.Sprintf(format, a...))
	}
	sw, why := plan()
	if sw == nil {
		keep("printed with the project's preset (%s).", why)
		return
	}
	p, ok := projects.SpoolPreset(s.projects.Presets(), sw.Machine, loaded)
	switch {
	case !ok && loaded.Name == "":
		return // a sub brand the farm has no preset of: nothing known for sure
	case !ok:
		keep("the farm has no preset of it for %s, printed with the project's preset.", sw.Machine)
		return
	case projects.SameFilament(meta, fm.Slot, baseOf(p.Name)):
		return
	case r.BedType != "" && !plateTakes(p, r.BedType):
		keep("%s does not print on the build plate on the printer (%s), printed with the project's preset.", p.Name, r.PrinterPlate)
		return
	}
	if err := sw.SetMaterial(fm.Slot, p); err != nil {
		keep("%v; printed with the project's preset.", err)
		return
	}
	r.warn("spool_preset", "Filament %d: %s is loaded in %s, the project has %s: sliced with the spool's preset %s.",
		fm.Slot, spool, fm.TrayName, project, p.Name)
}

// baseOf is a preset name without its "@..." part.
func baseOf(name string) string {
	if i := strings.Index(name, " @"); i >= 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name)
}

// plateTakes tells whether a filament preset prints on a plate (Bambu key of
// the plate): its bed temperature there is not 0.
func plateTakes(p presets.Preset, key string) bool {
	temps := p.List(key + "_temp")
	if len(temps) == 0 {
		return true // the preset does not say
	}
	for _, t := range temps {
		if v, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil && v > 0 {
			return true
		}
	}
	return false
}

// firstLayerBed is a filament preset's first-layer bed temperature on a plate
// (Bambu key), 0 when the preset does not say.
func firstLayerBed(p presets.Preset, key string) int {
	for _, k := range []string{key + "_temp_initial_layer", key + "_temp"} {
		for _, t := range p.List(k) {
			if v, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil && v > 0 {
				return int(v)
			}
		}
	}
	return 0
}

// plateCodes are the problems that may go away once the plate is checked.
var plateCodes = map[string]bool{"plate_unknown": true, "plate_filament": true, "plate_slicer": true, "plate_temp": true}

func onlyPlateProblems(r Result) bool {
	for _, p := range r.Problems {
		if !plateCodes[p.Code] {
			return false
		}
	}
	return true
}

// checkPlate finds out the plate before a print. Printers that read their
// plate, or show it to the camera, are checked every time (a plate swapped by
// hand is not seen otherwise); the others are set by hand.
func (s *Sender) checkPlate(ctx context.Context, printerID string) error {
	st, _ := s.hub.Get(printerID)
	if s.plates == nil || (!st.ReadsPlate && !st.CameraPlate && st.Plate != nil) {
		return nil
	}
	task := &printer.StorageTask{Kind: "upload", Title: "check the plate", Total: 1, Current: "plate", StartedAt: time.Now()}
	s.hub.SetStorageTask(printerID, task)
	p, err := s.plates.Read(ctx, printerID)
	done := *task
	done.FinishedAt = time.Now()
	if err != nil {
		done.Failed, done.Error = 1, err.Error()
		s.hub.SetStorageTask(printerID, &done)
		var stopped *plates.StoppedError
		if errors.As(err, &stopped) || errors.Is(err, plates.ErrOnBed) {
			return err // never print on: something may be on the bed
		}
		if st.Plate != nil {
			s.log.Warn("plate check failed, the known plate is used", "printer", printerID, "plate", st.Plate.Type, "err", err)
			return nil
		}
		return fmt.Errorf("the farm could not check the plate (%v): set the plate on the printer page", err)
	}
	done.Done = 1
	s.hub.SetStorageTask(printerID, &done)
	s.log.Info("plate checked", "printer", printerID, "plate", p.Type, "source", p.Source)
	return nil
}

// notReady is the check of a slicer project that is not sliced (yet).
func notReady(f store.ProjectFile, state *projects.SliceState, plate int, st printer.Status) Result {
	r := Result{PrinterID: st.ID, Plate: plate, Problems: []Issue{}, Warnings: []Issue{}, Filaments: []FilamentMatch{},
		FileModel: projects.PrinterModel(f), ModelFrom: "file"}
	switch {
	case state == nil && r.FileModel != "" && !projects.SameModel(r.FileModel, groups.ModelOf(st)):
		r.problem("wrong_model", "The project is made for %s, this printer is %s.", r.FileModel, groups.ModelOf(st))
	case state == nil:
		r.problem("not_sliceable", "This is not a slicer project for a printer.")
	case state.State == "cannot" && state.Switch != nil:
		r.problem(state.Switch.Problem, "%s", state.Switch.Text)
	case state.State == "queued" || state.State == "slicing":
		r.problem("preparing", "The slicer is still working on this project: wait a moment.")
	default:
		r.problem("slice_failed", "The project could not be sliced: %s", state.Error)
	}
	return r
}

// checkOutputs checks the print file of a plate among the sliced outputs: one
// .gcode.3mf with every plate (Bambu Studio) or one .gcode per plate (OrcaSlicer).
func (s *Sender) checkOutputs(outs []projects.Output, plate int, st printer.Status, opt Options) Result {
	out, plates := pickOutput(outs, plate)
	r := CheckColors(out.Name, out.Meta, plate, st, s.farmModels(), opt.Colors, opt.Slots, opt.Fixed)
	if len(plates) > 1 {
		r.Plates = plates
		if plate == 0 {
			r.problem("choose_plate", "The project has %d plates: choose one.", len(plates))
		}
	}
	if out.Plate > 0 {
		r.Plate = out.Plate // G-code per plate: the file is the plate
	}
	if _, ok := s.launcher(st.ID); !ok {
		r.problem("unsupported", "The farm cannot start prints on this printer.")
	}
	r.OK = len(r.Problems) == 0
	return r
}

// partFixedS is about how long a print takes besides its things, in seconds:
// heating, tests, purging.
const partFixedS = 600

// PartTime is the time of a print with only a share (0..1) of the material of
// a plate that takes full seconds; the slicing for the print has the real one.
func PartTime(full int, share float64) int {
	fixed := min(full, partFixedS)
	return fixed + int(float64(full-fixed)*share)
}

// partOf is what the sliced outputs come to with only a share of the
// material of every plate.
func partOf(outs []projects.Output, share float64) []projects.Output {
	less := func(fs []projects.Filament) []projects.Filament {
		fs = append([]projects.Filament(nil), fs...)
		for i := range fs {
			fs[i].UsedG *= share
			fs[i].UsedM *= share
		}
		return fs
	}
	out := append([]projects.Output(nil), outs...)
	for i := range out {
		m := &out[i].Meta
		m.TimeS, m.WeightG, m.Filaments = PartTime(m.TimeS, share), m.WeightG*share, less(m.Filaments)
		m.Plates = append([]projects.Plate(nil), m.Plates...)
		for j := range m.Plates {
			p := &m.Plates[j]
			p.TimeS, p.WeightG, p.Filaments = PartTime(p.TimeS, share), p.WeightG*share, less(p.Filaments)
		}
	}
	return out
}

// copiesOf is what the sliced outputs of one copy come to with n copies on
// the plate: n times the filament and time (a little too much: the start of a
// print is counted n times). The file sliced for the print has the real data.
func copiesOf(outs []projects.Output, n int) []projects.Output {
	if n < 2 {
		return outs
	}
	k := float64(n)
	more := func(fs []projects.Filament) []projects.Filament {
		fs = append([]projects.Filament(nil), fs...)
		for i := range fs {
			fs[i].UsedG *= k
			fs[i].UsedM *= k
		}
		return fs
	}
	out := append([]projects.Output(nil), outs...)
	for i := range out {
		m := &out[i].Meta
		m.TimeS, m.WeightG, m.Filaments = m.TimeS*n, m.WeightG*k, more(m.Filaments)
		m.Plates = append([]projects.Plate(nil), m.Plates...)
		for j := range m.Plates {
			p := &m.Plates[j]
			p.TimeS, p.WeightG, p.Filaments = p.TimeS*n, p.WeightG*k, more(p.Filaments)
		}
	}
	return out
}

// countsOf is copiesOf for a project of several kinds: the filaments of the
// kinds on the plate, with what their products take (the wipe tower not counted).
func countsOf(outs []projects.Output, mix *projects.Mix, counts []int) []projects.Output {
	uses := mix.Uses(counts)
	only := func(fs []projects.Filament) ([]projects.Filament, float64) {
		var out []projects.Filament
		sum := 0.0
		for _, f := range fs {
			g, ok := uses[f.Slot]
			if !ok {
				continue
			}
			if f.UsedG > 0 {
				f.UsedM *= g / f.UsedG
			}
			f.UsedG = g
			sum += g
			out = append(out, f)
		}
		return out, sum
	}
	out := append([]projects.Output(nil), outs...)
	for i := range out {
		m := &out[i].Meta
		m.Filaments, m.WeightG = only(m.Filaments)
		m.Plates = append([]projects.Plate(nil), m.Plates...)
		for j := range m.Plates {
			m.Plates[j].Filaments, m.Plates[j].WeightG = only(m.Plates[j].Filaments)
		}
	}
	return out
}

// pickOutput returns the output that holds the plate, and the plates there are
// when every plate is a file of its own.
func pickOutput(outs []projects.Output, plate int) (projects.Output, []int) {
	if len(outs) == 0 {
		return projects.Output{}, nil
	}
	if len(outs) == 1 {
		return outs[0], nil
	}
	var plates []int
	pick := outs[0]
	for _, o := range outs {
		plates = append(plates, o.Plate)
		if o.Plate == plate {
			pick = o
		}
	}
	return pick, plates
}

func (s *Sender) launcher(printerID string) (printer.Launcher, bool) {
	d, ok := s.fleet.Driver(printerID)
	if !ok {
		return nil, false
	}
	l, ok := d.(printer.Launcher)
	return l, ok
}

// RemoteName is the file name on the printer: the project code, an ASCII
// version of the file name and the plate printed (when there is one and the
// name does not say it yet), e.g. "P0003_cat_h2s_plate2.gcode.3mf". Plates of
// one project then never share a file name on the printer.
func RemoteName(p *store.Project, file string, plate int) string {
	base := file
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	ext := ""
	lower := strings.ToLower(base)
	for _, e := range []string{".gcode.3mf", ".gcode", ".gco", ".3mf"} {
		if strings.HasSuffix(lower, e) {
			ext, base = e, base[:len(base)-len(e)]
			break
		}
	}
	slug := projects.Slug(base)
	if slug == "" {
		slug = "print"
	}
	if tag := "_plate" + strconv.Itoa(plate); plate > 0 && !strings.HasSuffix(slug, tag) {
		slug += tag
	}
	return p.Code + "_" + slug + ext
}

// Options of one print.
type Options struct {
	Timelapse bool `json:"timelapse"`
	// Colors is the colour rule: store.ColorsFile (default), store.ColorsManual, store.ColorsSame or store.ColorsOne.
	Colors string `json:"colors"`
	// Slots are the slots a person chose for the filaments of the file (by
	// filament number), under the colour rules "manual", "same" and "one".
	Slots map[int]printer.TrayRef `json:"slots,omitempty"`
	// Fixed are the colours fixed for the filaments of the task under the
	// colour rule "same" (by filament number).
	Fixed map[int]store.TaskColor `json:"fixed,omitempty"`
	// TaskID is the queue task the print is for (0: sent from the project page).
	TaskID int64 `json:"task_id"`
	// Pieces are the pieces on the plate of a serial task (0 = ordinary).
	Pieces int `json:"pieces,omitempty"`
	// Copies of the project to lay out on the plate (0 or 1 = its own layout).
	Copies int `json:"copies,omitempty"`
	// Counts are the products of every kind to lay out, for a project of
	// several kinds (projects.Mix); Copies is not used then.
	Counts []int `json:"counts,omitempty"`
	// Parts prints only these things of the plate (projects.PlatePart.Key):
	// Share is their part of its material, Only their names for people and
	// TaskPlate the plate of the task that asks for them.
	Parts     []string `json:"parts,omitempty"`
	Share     float64  `json:"share,omitempty"`
	Only      string   `json:"only,omitempty"`
	TaskPlate int      `json:"task_plate,omitempty"`
}

// Send checks the slicer project, slices it again, checks the fresh print file,
// uploads it to the printer and starts the print, without asking anyone (the
// farm's own resend after a "wrong plate" refusal). The slicing and the upload
// show on the printer as storage tasks.
func (s *Sender) Send(ctx context.Context, p *store.Project, f store.ProjectFile, printerID string, plate int, opt Options) (Result, error) {
	pr, r, err := s.Prepare(ctx, p, f, printerID, plate, opt, nil)
	if err != nil {
		return r, err
	}
	return s.Commit(ctx, pr.ID)
}

// Prepare checks the slicer project, slices it for the printer, checks the
// fresh print file and draws it: the print waits for a person to confirm it
// (Commit) or not (Discard), at most confirmFor. Meanwhile the printer gets no
// other print. onDrop (may be nil) is called when the print is not sent:
// discarded or not confirmed in time.
func (s *Sender) Prepare(ctx context.Context, p *store.Project, f store.ProjectFile, printerID string, plate int, opt Options,
	onDrop func()) (*Prepared, Result, error) {
	if power.Stopping() {
		return nil, Result{}, power.ErrStopping
	}
	if s.held != nil && s.held(ctx, printerID) {
		return nil, Result{}, ErrHeld
	}
	defer power.Begin(fmt.Sprintf("slicing %s plate %d for printer %s", p.Code, plate, printerID))()
	r, err := s.Check(f, printerID, plate, opt)
	if err != nil {
		return nil, r, err
	}
	if !r.OK && !onlyPlateProblems(r) {
		return nil, r, ErrNotPrintable
	}
	l, _ := s.launcher(printerID)
	s.mu.Lock()
	if s.busy[printerID] {
		s.mu.Unlock()
		return nil, r, ErrNotPrintable
	}
	s.busy[printerID] = true
	s.mu.Unlock()
	kept := false // the prepared print keeps the printer and the work folder
	defer func() {
		if !kept {
			s.free(printerID)
		}
	}()

	if s.chips != nil {
		s.chips(ctx, printerID) // the AMS turns a spool: up to half a minute
	}

	// The plate on the printer decides the plate the file is sliced for.
	if err := s.checkPlate(ctx, printerID); err != nil {
		var stopped *plates.StoppedError
		if errors.Is(err, plates.ErrOnBed) {
			r.problem("bed_not_clear", "The printer still sees something on its bed: take everything off and confirm that the bed is clear.")
		} else if errors.As(err, &stopped) {
			r.problem("bed_check", "The printer could not check its bed: %s Look whether something is still on the bed, then start again.", stopped.Text)
		} else {
			r.problem("plate_unknown", "%v", err)
		}
		r.OK = false
		return nil, r, ErrNotPrintable
	}
	if r, err = s.check(f, printerID, plate, opt, true); err != nil {
		return nil, r, err
	}
	if !r.OK {
		return nil, r, ErrNotPrintable
	}
	checked := r.Mapping // compared with a fresh check at the confirmation

	// A project made for another printer model is switched to this one.
	now, _ := s.hub.Get(printerID)
	sw := s.projects.SwitchFor(p, f, groups.ModelOf(now))
	scratch := r
	scratch.Problems = append([]Issue(nil), r.Problems...)
	scratch.Warnings = append([]Issue(nil), r.Warnings...)
	if msw := s.materials(f, now, &scratch); msw != nil {
		sw = msw // other materials: sliced with their presets
	}
	if sw != nil && !sw.OK() {
		r.problem(sw.Problem, "%s", sw.Text)
		r.OK = false
		return nil, r, ErrNotPrintable
	}

	// Slice the project now: what is printed is exactly the project as it is.
	name := path.Base(f.Path)
	slicing := &printer.StorageTask{Kind: "upload", Title: "slice " + name, Total: 1, Current: name, StartedAt: time.Now()}
	s.hub.SetStorageTask(printerID, slicing)
	// Two nozzles: each filament on the nozzle its slot feeds.
	before, _ := s.hub.Get(printerID)
	nozzles := NozzlesFor(before, r)
	work, outs, err := s.projects.SliceNow(ctx, p, f, projects.Changes{Nozzles: nozzles, BedType: r.SliceFor, Switch: sw,
		Merge: r.Merge, Place: sw == nil, Colours: spoolColours(r), Copies: opt.Copies, Counts: opt.Counts,
		Parts: opt.Parts, PartPlate: r.Plate})
	sliced := *slicing
	sliced.FinishedAt = time.Now()
	if err != nil {
		sliced.Failed, sliced.Error = 1, err.Error()
		s.hub.SetStorageTask(printerID, &sliced)
		return nil, r, fmt.Errorf("slicing for the print failed: %w", err)
	}
	defer func() {
		if !kept {
			os.RemoveAll(work)
		}
	}()
	sliced.Done = 1
	s.hub.SetStorageTask(printerID, &sliced)

	st, _ := s.hub.Get(printerID)
	sliceFor := r.SliceFor
	r = s.checkOutputs(outs, r.Plate, st, opt)
	out, _ := pickOutput(outs, r.Plate)
	if sliceFor != "" && r.SliceFor != "" {
		r.problem("plate_slice", "The file was sliced for the %s, but the slicer did not take that plate.", sliceFor)
		r.OK = false
	}
	if nozzles != nil {
		checkNozzles(&r, out.Meta, r.Plate, st, nozzles)
		r.OK = len(r.Problems) == 0
	}
	if !r.OK {
		return nil, r, ErrNotPrintable
	}
	full := out.Path

	// The picture for the person who confirms the print: always drawn by the
	// farm, in the colours of the spools the print takes.
	pic, err := preview.Picture(full, r.Plate, previewColors(r.Mapping, st, usedFilaments(out.Meta, r.Plate)), confirmSize)
	if err != nil {
		s.log.Warn("no picture of the sliced print", "printer", printerID, "file", out.Name, "err", err)
	}

	// The picture on the printer's screen: the print in the colours of the
	// spools it is printed with. Only a picture: the print goes without it.
	if !s.farmPicture(ctx) {
		// The owner chose the slicer's own picture.
	} else if pv, err := withPreview(work, full, r, st, out.Meta); err != nil {
		s.log.Warn("no screen picture for the print", "printer", printerID, "file", out.Name, "err", err)
	} else {
		full = pv
	}

	// Creality: renumber the tools to the CFS slots that hold the filaments.
	if !isBambu(st) {
		if tools := ToolMap(r.Mapping); tools != nil {
			tmp, err := s.remapped(work, full, tools)
			if err != nil {
				return nil, r, err
			}
			s.log.Info("tools renumbered for the CFS", "printer", printerID, "tools", tools)
			full = tmp
		}
	}

	pr := &Prepared{ID: newPrepID(), Result: r, Picture: pic, Expires: time.Now().Add(confirmFor), printerID: printerID,
		p: p, f: f, plate: plate, opt: opt, checked: checked, work: work, full: full, out: out, st: st, l: l, onDrop: onDrop}
	s.mu.Lock()
	s.prepared[pr.ID] = pr
	pr.timer = time.AfterFunc(confirmFor, func() { s.drop(pr.ID, "not confirmed in time") })
	s.mu.Unlock()
	kept = true
	s.log.Info("print prepared", "id", pr.ID, "project", p.Code, "file", f.Path, "printer", printerID, "plate", r.Plate)
	return pr, r, nil
}

// Commit sends a prepared print to its printer and starts it. The printer is
// checked again first: the print is not sent when its slots or state changed.
func (s *Sender) Commit(ctx context.Context, id string) (Result, error) {
	s.mu.Lock()
	pr := s.prepared[id]
	delete(s.prepared, id)
	if pr != nil {
		pr.timer.Stop()
	}
	s.mu.Unlock()
	if pr == nil {
		return Result{}, ErrNoPrepared
	}
	defer s.free(pr.printerID)
	defer os.RemoveAll(pr.work)
	if power.Stopping() {
		return pr.Result, power.ErrStopping
	}
	p, f, printerID, opt, out, st, l, full := pr.p, pr.f, pr.printerID, pr.opt, pr.out, pr.st, pr.l, pr.full
	defer power.Begin(fmt.Sprintf("sending %s plate %d to printer %s", p.Code, pr.Result.Plate, printerID))()
	r := pr.Result
	if now, err := s.check(f, printerID, pr.plate, opt, true); err != nil {
		return now, err
	} else if !now.OK || !sameSlots(now.Mapping, pr.checked) {
		now.problem("printer_changed", "The printer changed after slicing (state, slots or plate): start the print again.")
		now.OK = false
		return now, ErrNotPrintable
	}

	src, err := os.Open(full)
	if err != nil {
		return r, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return r, err
	}
	remote := RemoteName(p, out.Name, r.Plate)
	if opt.TaskPlate > 0 { // not the whole plate: a name of its own
		name, ext, _ := strings.Cut(remote, ".")
		remote = fmt.Sprintf("%s_part%d.%s", name, max(1, opt.TaskPlate/1000), ext)
	}
	s.jobs.Sending(printerID, remote)
	task := &printer.StorageTask{Kind: "upload", Title: "send " + remote, Total: 1, TotalBytes: info.Size(),
		Current: remote, StartedAt: time.Now()}
	s.hub.SetStorageTask(printerID, task)
	last := time.Time{}
	progress := func(n int64) {
		if time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		t := *task
		t.Bytes = n
		s.hub.SetStorageTask(printerID, &t)
	}
	s.log.Info("sending print", "project", p.Code, "file", f.Path, "printer", printerID, "as", remote, "plate", r.Plate,
		"timelapse", opt.Timelapse)
	remotePath, err := l.Upload(ctx, remote, src, info.Size(), progress)
	done := *task
	done.FinishedAt = time.Now()
	if err != nil {
		done.Failed, done.Error = 1, err.Error()
		s.hub.SetStorageTask(printerID, &done)
		return r, err
	}
	done.Done, done.Bytes = 1, info.Size()
	s.hub.SetStorageTask(printerID, &done)

	link := store.JobLink{ProjectID: p.ID, FileID: f.ID, Run: p.Run, Path: remotePath, Timelapse: opt.Timelapse,
		Plan: jobPlan(out.Meta, r, st), Picture: pr.Picture}
	link.Plan.Plate = r.Plate
	if link.Plan.PlateName = projects.PlateName(projects.MetaOf(f), r.Plate); link.Plan.PlateName == "" {
		link.Plan.PlateName = projects.PlateName(out.Meta, r.Plate)
	}
	if len(opt.Parts) > 0 {
		link.Plan.PlateName = strings.TrimSpace(link.Plan.PlateName + " (only " + opt.Only + ")")
	}
	if opt.TaskID > 0 {
		link.Run, link.TaskID, link.Plate, link.Pieces, link.Kinds = 0, opt.TaskID, r.Plate, opt.Pieces, opt.Counts
		if mix := projects.MetaOf(f).Mix; mix != nil && len(opt.Counts) > 0 {
			link.KindG = mix.PieceGrams()
		}
		if opt.TaskPlate > 0 {
			link.Plate = opt.TaskPlate
		}
	}
	s.jobs.Expect(printerID, link)
	err = l.StartPrint(ctx, printer.StartRequest{Path: remotePath,
		Name:  strings.TrimSuffix(strings.TrimSuffix(remote, ".3mf"), ".gcode"),
		Plate: r.Plate, Filaments: r.Mapping, BedLeveling: true, Timelapse: opt.Timelapse, BedType: startBedType(st, r)})
	if err == nil {
		s.mu.Lock()
		retried := false
		if prev := s.last[printerID]; prev != nil && prev.file.ID == f.ID && prev.opt.TaskID == opt.TaskID &&
			time.Since(prev.at) < retryWindow {
			retried = prev.retried
		}
		s.last[printerID] = &sent{project: p, file: f, plate: r.Plate, opt: opt, at: time.Now(), retried: retried}
		s.mu.Unlock()
	}
	tl := "timelapse off"
	if opt.Timelapse {
		tl = "timelapse on"
	}
	where := fmt.Sprintf("run %d", p.Run)
	data := map[string]any{"project_id": p.ID, "file_id": f.ID, "file": remotePath, "timelapse": opt.Timelapse}
	if opt.TaskID > 0 {
		where = fmt.Sprintf("task %d, plate %d", opt.TaskID, r.Plate)
		data["task_id"], data["plate"] = opt.TaskID, r.Plate
	} else {
		data["run"] = p.Run
	}
	msg := fmt.Sprintf("print sent: %s (project %s %s, %s, %s)", remote, p.Code, p.Name, tl, where)
	kind := "print_sent"
	if err != nil {
		msg = fmt.Sprintf("print not started: %s: %v", remote, err)
		kind = "print_send_failed"
	}
	s.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: kind, Message: msg,
		Data: data})
	s.log.Info(kind, "printer", printerID, "file", remotePath, "err", err)
	if err == nil {
		for _, w := range r.Warnings {
			if w.Code == "filament_low" {
				s.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "filament_low",
					Message: fmt.Sprintf("%s: %s", remote, w.Text), Data: data})
			}
		}
	}
	return r, err
}

// startBedType is the plate named in the print command. Only printers that
// read their plate get it: they compare it with the plate they read and stop
// before printing when it differs (the farm then sends the print again).
func startBedType(st printer.Status, r Result) string {
	if !st.ReadsPlate {
		return ""
	}
	return r.BedType
}

// retryWindow is how long after a send a "wrong plate" refusal of the printer
// makes the farm send the print once more.
const retryWindow = 20 * time.Minute

// Run sends a print again once when the printer refused it for a wrong
// plate: the printer has read the plate by then, so the farm slices the print
// for that plate. Runs until ctx ends.
func (s *Sender) Run(ctx context.Context) {
	updates, unsubscribe := s.hub.Subscribe()
	defer unsubscribe()
	errs := map[string]string{} // last print error of each printer: only a new refusal counts
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-updates:
			if !ok {
				return
			}
			if msg.Type != "status" || msg.Printer == nil {
				continue
			}
			id := msg.Printer.ID
			prev, seen := errs[id]
			errs[id] = msg.Printer.PrintError
			if !seen || prev == printer.PlateMismatch || msg.Printer.PrintError != printer.PlateMismatch {
				continue
			}
			s.mu.Lock()
			last := s.last[id]
			again := last != nil && !last.retried && time.Since(last.at) < retryWindow
			if again {
				last.retried = true
			}
			s.mu.Unlock()
			if again {
				go s.retry(ctx, id, last)
			}
		}
	}
}

func (s *Sender) retry(ctx context.Context, printerID string, last *sent) {
	// The printer pauses the refused print before printing anything (H2D):
	// the farm stops its own print (the owner agreed to this, 2026-12-04).
	time.Sleep(3 * time.Second)
	if st, ok := s.hub.Get(printerID); ok && st.PrintError == printer.PlateMismatch &&
		(st.State == printer.StatePaused || st.State == printer.StatePreparing || st.State == printer.StatePrinting) {
		d, ok := s.fleet.Driver(printerID)
		c, ok2 := d.(printer.Commander)
		if !ok || !ok2 {
			s.log.Warn("cannot stop the refused print", "printer", printerID)
			return
		}
		s.log.Info("stopping the print the printer refused for the plate", "printer", printerID)
		if err := c.Command(ctx, printer.ActionStop); err != nil {
			s.log.Warn("stopping the refused print failed", "printer", printerID, "err", err)
			s.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "print_send_failed",
				Message: fmt.Sprintf("wrong plate for %s: stopping the print failed: %v", path.Base(last.file.Path), err)})
			return
		}
	}
	// Wait for the printer to leave the refused print.
	for i := 0; i < 60; i++ {
		st, ok := s.hub.Get(printerID)
		if !ok || !st.Online {
			return
		}
		if st.State != printer.StatePreparing && st.State != printer.StatePrinting && st.State != printer.StatePaused {
			// The job tracker closes the stopped job (no print on the bed) on the
			// same state change; give it a moment.
			time.Sleep(3 * time.Second)
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
	st, _ := s.hub.Get(printerID)
	plate := "unknown"
	if st.Plate != nil {
		plate = st.Plate.Type
	}
	s.log.Info("printer refused the plate, sending again", "printer", printerID, "file", last.file.Path, "plate", plate)
	s.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "plate_retry",
		Message: fmt.Sprintf("wrong plate for %s: the farm sends it again for the plate on the printer", path.Base(last.file.Path))})
	if _, err := s.Send(ctx, last.project, last.file, printerID, last.plate, last.opt); err != nil {
		s.log.Warn("sending again failed", "printer", printerID, "err", err)
		s.hub.Emit(printer.Event{PrinterID: printerID, Time: time.Now(), Kind: "print_send_failed",
			Message: fmt.Sprintf("sending %s again failed: %v", path.Base(last.file.Path), err)})
	}
}

// withPreview writes a copy of the print file into dir with the picture the
// printer shows drawn from its G-code, and returns its path.
func withPreview(dir, full string, r Result, st printer.Status, m projects.Meta) (string, error) {
	colors := previewColors(r.Mapping, st, usedFilaments(m, r.Plate))
	dst := filepath.Join(dir, "preview-"+filepath.Base(full))
	if strings.HasSuffix(strings.ToLower(full), ".3mf") {
		return dst, preview.Into3MF(dst, full, r.Plate, colors)
	}
	return dst, preview.IntoGCode(dst, full, colors)
}

// spoolColours are the colours of the spools the filaments of the file print
// from (filament number, 1-based -> colour), so the flushing volumes fit the
// real colours (see projects.Changes.Colours). A filament merged into another
// one prints as that one and is left out.
func spoolColours(r Result) map[int]string {
	out := map[int]string{}
	for _, fm := range r.Filaments {
		if fm.Tray == nil || fm.TrayColor == "" {
			continue
		}
		if _, merged := r.Merge[fm.Slot]; merged {
			continue
		}
		out[fm.Slot] = fm.TrayColor
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// previewColors is the colour of each filament of the file (index = number -
// 1): the spool in the slot it is printed from, else the file's own colour.
func previewColors(mapping []*printer.TrayRef, st printer.Status, used []projects.Filament) []color.RGBA {
	n := len(mapping)
	for _, f := range used {
		n = max(n, f.Slot)
	}
	colors := make([]color.RGBA, n)
	for _, f := range used {
		if c, ok := preview.ParseColor(f.Color); ok && f.Slot >= 1 {
			colors[f.Slot-1] = c
		}
	}
	for i, ref := range mapping {
		if ref == nil {
			continue
		}
		for _, t := range st.Trays {
			if t.Unit != ref.Unit || t.Slot != ref.Slot || (ref.ExtID != 0 && t.ExtID != ref.ExtID) {
				continue
			}
			hex := t.Color
			if len(t.Colors) > 0 {
				hex = t.Colors[0]
			}
			if c, ok := preview.ParseColor(hex); ok {
				colors[i] = c
			}
			break
		}
	}
	return colors
}

// remapped writes a copy of a G-code file with the tools renumbered into dir
// and returns its path.
func (s *Sender) remapped(dir, full string, tools map[int]int) (string, error) {
	in, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, "remap-*.gcode")
	if err != nil {
		return "", err
	}
	n, err := RemapTools(out, in, tools)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n == 0 {
		err = fmt.Errorf("the G-code has no tool changes (T0, T1...) to point at the CFS slots")
	}
	if err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return filepath.Clean(out.Name()), nil
}

// jobPlan is the slicer's estimate of the plate being printed, with the slot
// every filament is fed from, kept with the job to compare with the outcome.
func jobPlan(m projects.Meta, r Result, st printer.Status) *store.JobPlan {
	plan := &store.JobPlan{Model: groups.ModelOf(st), EstTimeS: m.TimeS, EstChanges: m.FilamentChanges,
		Filaments: []store.JobFilament{}, Slicer: m.App, MachinePreset: m.PrinterID, ProcessPreset: m.PrintProfile,
		LayerHeight: m.LayerHeight, SliceBed: m.BedType}
	if st.Plate != nil && st.Plate.Type != "" {
		plan.BuildPlate = st.Plate.Type
	} else {
		plan.BuildPlate = r.PrinterPlate
	}
	fils := m.Filaments
	for _, pl := range m.Plates {
		if pl.Index == r.Plate && (pl.TimeS > 0 || len(pl.Filaments) > 0) {
			plan.EstTimeS, plan.EstChanges, fils = pl.TimeS, pl.FilamentChanges, pl.Filaments
		}
	}
	if r.TimeS > 0 {
		plan.EstTimeS = r.TimeS
	}
	byNum := map[int]projects.Filament{}
	for _, f := range fils {
		byNum[f.Slot] = f
	}
	for _, fm := range r.Filaments {
		f := byNum[fm.Slot]
		jf := store.JobFilament{Filament: fm.Slot, Type: fm.Type, Color: fm.Color, EstG: fm.UsedG, EstM: f.UsedM,
			Unit: -2, Extruder: -1, UsedG: -1, UsedM: -1, Preset: f.Profile, RemainStartG: -1, RemainStartPct: -1,
			RemainEndG: -1, RemainEndPct: -1}
		if jf.Preset == "" {
			for _, mf := range m.Filaments {
				if mf.Slot == fm.Slot {
					jf.Preset = mf.Profile
				}
			}
		}
		if jf.EstG == 0 {
			jf.EstG = f.UsedG
		}
		if fm.Tray != nil {
			jf.Unit, jf.Slot, jf.ExtID = fm.Tray.Unit, fm.Tray.Slot, fm.Tray.ExtID
			for _, t := range st.Trays {
				if t.Unit == fm.Tray.Unit && t.Slot == fm.Tray.Slot && t.ExtID == fm.Tray.ExtID {
					jf.FeedFrom(t)
				}
			}
		}
		if n := st.NozzleOf(jf.Extruder); n != nil {
			jf.NozzleDiameter, jf.NozzleType = n.NozzleDiameter, n.NozzleType
		}
		plan.Filaments = append(plan.Filaments, jf)
	}
	return plan
}
