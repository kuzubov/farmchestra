package projects

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/slicer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Print files (G-code) are never kept in a project: what goes to a printer is
// sliced from the slicer project (3MF) at the moment it is sent. To show time,
// weight and filaments, and to check printers before that, every slicer project
// is also sliced in the background into a hidden cache
// (<project>/.farm/cache/<file id>/). A changed project is sliced again.

// SliceState is the background slicing state of one slicer project, as it is
// or switched to another printer model.
type SliceState struct {
	// State: queued, slicing, done, failed, no_slicer; cannot = the project
	// cannot be switched to that printer model (Switch tells why).
	State  string    `json:"state"`
	Slicer string    `json:"slicer,omitempty"`
	Error  string    `json:"error,omitempty"`
	Log    string    `json:"log,omitempty"`
	At     time.Time `json:"at,omitzero"`
	// Switch is set when the project is sliced for another printer model.
	Switch *Switch `json:"switch,omitempty"`
	// Colours is the check of the filaments per layer of a multi-colour
	// project sliced by Bambu Studio (see ColourCheck).
	Colours *ColourCheck `json:"colours,omitempty"`
	// Findings is what is wrong with the project (its own model only), Fixing
	// that the farm is repairing it now, FixError why that did not work.
	Findings []Finding `json:"findings,omitempty"`
	Fixing   bool      `json:"fixing,omitempty"`
	FixError string    `json:"fix_error,omitempty"`

	source  time.Time // modification time of the project when this state was made
	stamp   time.Time // presets used (switched projects)
	outputs []Output  // cached print files, when done
	meta    *Meta     // what they say, all plates together
}

// ModelSlice is a slicer project switched to another printer model of the farm.
type ModelSlice struct {
	Model    string      `json:"model"`
	Slice    *SliceState `json:"slice"`
	Estimate *Meta       `json:"estimate,omitempty"`
}

// Output is one print file sliced from a slicer project.
type Output struct {
	Name  string `json:"name"`            // file name, e.g. cat.gcode.3mf, cat_plate2.gcode
	Plate int    `json:"plate,omitempty"` // 0 = every plate in one file (.gcode.3mf)
	Path  string `json:"-"`               // full path
	Meta  Meta   `json:"-"`
}

type sliceJob struct {
	projectID int64
	fileID    int64
	path      string   // slicer project, relative to the project folder
	model     string   // printer model switched to, "" = as it is
	layout    bool     // find how many copies fit on the plate (see Layout)
	check     bool     // only look for problems (see checkOne)
	fixes     []string // repair the project (see FixProject)
}

// sliceKey names one slicing: a file as it is (model "") or switched to a
// printer model (squashed, see squash).
type sliceKey struct {
	file  int64
	model string
}

type slicing struct {
	paths slicer.Paths
	queue chan sliceJob
	mu    sync.Mutex
	state map[sliceKey]*SliceState
	// layouts is how many copies of a project fit on a plate, by the same keys.
	layouts map[sliceKey]*Layout
	// gone are projects being deleted: their queued jobs are skipped.
	gone map[int64]bool
	// The job running now: its project, a way to stop it and a signal when done.
	curProject int64
	curCancel  context.CancelFunc
	curDone    chan struct{}
	// byModel is the slicer for the projects of a printer model (squashed
	// model -> "bambu" or "orca"); a model not in it uses the project's own slicer.
	byModel map[string]string
}

// ErrNotSliced is returned when a slicer project has no print file yet.
var ErrNotSliced = errors.New("the slicer project is not sliced yet")

// UseSlicers turns on slicing; RunSlicing must be started.
func (m *Manager) UseSlicers(p slicer.Paths) {
	m.slicing = &slicing{paths: p, queue: make(chan sliceJob, 256), state: map[sliceKey]*SliceState{}, layouts: map[sliceKey]*Layout{}, byModel: map[string]string{},
		gone: map[int64]bool{}}
}

// UsePresets lets the farm switch projects to other printer models.
func (m *Manager) UsePresets(ps PresetSource) { m.presets = ps }

// Presets are the stored slicer presets (nil when not in use).
func (m *Manager) Presets() PresetSource { return m.presets }

// SetSlicerMap sets which slicer slices the projects of each printer model:
// model -> "bambu" (Bambu Studio) or "orca" (OrcaSlicer); a model left out
// uses the slicer that wrote the project, and a project switched to it is
// sliced with OrcaSlicer.
func (m *Manager) SetSlicerMap(byModel map[string]string) {
	if m.slicing == nil {
		return
	}
	clean := map[string]string{}
	for model, kind := range byModel {
		if kind == "bambu" || kind == "orca" {
			clean[squash(model)] = kind
		}
	}
	m.slicing.mu.Lock()
	m.slicing.byModel = clean
	m.slicing.mu.Unlock()
}

// switchSlicer is the slicer of a project switched to model. The switch
// writes OrcaSlicer's presets into the project; Bambu Studio slices it alike
// for a Bambu Lab printer: it reads the presets by name (OrcaSlicer's Bambu
// Lab system presets carry the same names) and keeps the changes listed in
// different_settings_to_system. So a Bambu Lab model set to Bambu Studio is
// sliced with it, every other model with OrcaSlicer.
func (m *Manager) switchSlicer(model string) string {
	if m.slicing != nil && wantsSliced3MF(model) {
		m.slicing.mu.Lock()
		kind := m.slicing.byModel[squash(model)]
		m.slicing.mu.Unlock()
		if kind == "bambu" {
			return "bambu"
		}
	}
	return "orca"
}

// SlicerFor is the slicer ("bambu" or "orca") that slices a project written
// by app for its own printer model.
func (m *Manager) SlicerFor(app, model string) string {
	if m.slicing != nil {
		m.slicing.mu.Lock()
		kind := m.slicing.byModel[squash(model)]
		m.slicing.mu.Unlock()
		if kind != "" {
			return kind
		}
	}
	return slicer.ForApp(app)
}

// FarmModels are the printer models of the farm's printers.
func (m *Manager) FarmModels() []string {
	var out []string
	for _, st := range m.groups.Printers() {
		model := groups.ModelOf(st)
		if model == "" {
			continue
		}
		seen := false
		for _, o := range out {
			seen = seen || SameModel(o, model)
		}
		if !seen {
			out = append(out, model)
		}
	}
	sort.Strings(out)
	return out
}

// Slicers reports the slicer programs in use.
func (m *Manager) Slicers() slicer.Paths {
	if m.slicing == nil {
		return slicer.Paths{}
	}
	return m.slicing.paths
}

// RunSlicing slices queued projects one at a time until ctx ends.
func (m *Manager) RunSlicing(ctx context.Context) {
	if m.slicing == nil {
		return
	}
	for {
		if power.Stopping() {
			// The farm is stopping: slicing waits (what is left is sliced
			// again after the next start).
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case j := <-m.slicing.queue:
			m.runJob(ctx, j)
		}
	}
}

// runJob runs one slicing job so that deleting its project can stop it.
func (m *Manager) runJob(ctx context.Context, j sliceJob) {
	s := m.slicing
	s.mu.Lock()
	if s.gone[j.projectID] {
		s.mu.Unlock()
		return
	}
	jctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.curProject, s.curCancel, s.curDone = j.projectID, cancel, done
	s.mu.Unlock()
	what := "slicing " + j.path
	if j.model != "" {
		what += " for " + j.model
	}
	defer power.Begin(what)()
	defer func() {
		cancel()
		s.mu.Lock()
		s.curProject, s.curCancel, s.curDone = 0, nil, nil
		s.mu.Unlock()
		close(done)
	}()
	switch {
	case j.layout:
		m.layoutOne(jctx, j)
	case j.check:
		m.checkOne(jctx, j)
	case len(j.fixes) > 0:
		m.fixOne(jctx, j)
	default:
		m.sliceOne(jctx, j)
	}
}

// stopSlicing keeps the slicing of a project from starting and stops the job
// that runs for it now, waiting (up to a minute) until it has ended.
func (m *Manager) stopSlicing(projectID int64) {
	s := m.slicing
	if s == nil {
		return
	}
	s.mu.Lock()
	s.gone[projectID] = true
	var done chan struct{}
	if s.curProject == projectID && s.curCancel != nil {
		s.curCancel()
		done = s.curDone
	}
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(time.Minute):
			m.log.Warn("slicing did not stop for a deleted project", "project", projectID)
		}
	}
}

// forgetFileSlices drops the slicing states of files that are gone.
func (m *Manager) forgetFileSlices(files []store.ProjectFile) {
	s := m.slicing
	if s == nil || len(files) == 0 {
		return
	}
	ids := map[int64]bool{}
	for _, f := range files {
		ids[f.ID] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.state {
		if ids[k.file] {
			delete(s.state, k)
		}
	}
	for k := range s.layouts {
		if ids[k.file] {
			delete(s.layouts, k)
		}
	}
}

// outputBase is the name of the print files made from a slicer project:
// "slicer/cat_h2s.3mf" -> "cat_h2s".
func outputBase(rel string) string {
	b := path.Base(rel)
	return strings.TrimSuffix(b, path.Ext(b))
}

// cacheDir is where the background slicing of a project keeps its print
// files: <file id> as it is, <file id>-<model> switched to another printer.
func (m *Manager) cacheDir(p *store.Project, fileID int64, model string) string {
	name := fmt.Sprintf("%d", fileID)
	if model != "" {
		name += "-" + squash(model)
	}
	return filepath.Join(m.Dir(p), farmDir, "cache", name)
}

// outputsFile lists the print files of a slicing run in its folder;
// slicerFile names the slicer that made them.
const (
	outputsFile = "outputs.json"
	slicerFile  = "slicer.txt"
	coloursFile = "colours.json"
)

// Printable reports whether a file is a slicer project the farm can slice and
// print: a 3MF that names its printer.
func Printable(f store.ProjectFile) bool {
	if f.Kind != FileSlicer {
		return false
	}
	var meta Meta
	_ = json.Unmarshal(f.Meta, &meta)
	return meta.PrinterModel != "" && meta.Error == ""
}

// sliceState returns the state of a slicer project as it is, and queues it
// when its cache is missing or older than the project. Called with m.mu held (from sync).
func (m *Manager) sliceState(p *store.Project, f store.ProjectFile) *SliceState {
	if m.slicing == nil || !Printable(f) {
		return nil
	}
	return m.stateFor(p, f, "", nil)
}

// modelSlices returns the state of a slicer project switched to every other
// printer model of the farm, and queues what is missing. Called with m.mu held.
func (m *Manager) modelSlices(p *store.Project, f store.ProjectFile) []ModelSlice {
	if !Printable(f) {
		return nil
	}
	var meta Meta
	_ = json.Unmarshal(f.Meta, &meta)
	locked := m.variantLocked(p, VariantOf(f.Path))
	var out []ModelSlice
	for _, model := range m.FarmModels() {
		if SameModel(model, meta.PrinterModel) {
			continue
		}
		sw := m.planSwitch(f, model, locked)
		if m.slicing == nil {
			st := &SliceState{State: "no_slicer", Error: "slicing is off", Switch: &sw}
			if !sw.OK() {
				st.State, st.Error = "cannot", sw.Text
			}
			out = append(out, ModelSlice{Model: model, Slice: st})
			continue
		}
		ms := ModelSlice{Model: model, Slice: m.stateFor(p, f, model, &sw)}
		if ms.Slice.State == "done" {
			_, _, ms.Estimate = m.Estimate(f, model)
		}
		out = append(out, ms)
	}
	return out
}

// planSwitch is PlanSwitch with the variant's lock.
func (m *Manager) planSwitch(f store.ProjectFile, model string, locked bool) Switch {
	var meta Meta
	_ = json.Unmarshal(f.Meta, &meta)
	if locked {
		return Switch{Model: model, From: meta.PrinterModel, Problem: "locked",
			Text: fmt.Sprintf("This variant prints only on %s, the printer model of its project.", meta.PrinterModel)}
	}
	if m.presets == nil {
		return PlanSwitch(meta, model, nil)
	}
	// Sliced for its own model, the project tells what each plate really takes
	// on the bed (wipe tower, brim): the switch fits that.
	if _, _, own := m.Estimate(f, ""); own != nil {
		foot := map[int]*Box{}
		for _, p := range own.Plates {
			foot[p.Index] = p.Footprint
		}
		for i := range meta.Plates {
			meta.Plates[i].Footprint = foot[meta.Plates[i].Index]
		}
	}
	sw := PlanSwitch(meta, model, m.presets)
	if sw.OK() && sw.areas != nil && m.amsNozzles != nil {
		if err := sw.Place(nil, m.amsNozzles(model)); err != nil {
			return sw.fail("does_not_fit", "%v", err)
		}
	}
	return sw
}

// UseAMSNozzles tells the farm which printer extruders have an AMS on its
// printers of a model; a switch to a two-nozzle printer puts the plates where
// those nozzles reach.
func (m *Manager) UseAMSNozzles(fn func(model string) []int) { m.amsNozzles = fn }

// SwitchFor is how a slicer project of a project is switched to a printer
// model, fresh from the presets now; nil when the project is made for that model.
func (m *Manager) SwitchFor(p *store.Project, f store.ProjectFile, model string) *Switch {
	var meta Meta
	_ = json.Unmarshal(f.Meta, &meta)
	if model == "" || SameModel(meta.PrinterModel, model) {
		return nil
	}
	sw := m.planSwitch(f, model, m.variantLocked(p, VariantOf(f.Path)))
	return &sw
}

func (m *Manager) presetStamp() time.Time {
	if m.presets == nil {
		return time.Time{}
	}
	return m.presets.Stamp()
}

// bambuSwitchChanged is when switching a project for Bambu Studio last
// changed (flushing volumes worked out for the new model): switched slicings
// made before are made again.
var bambuSwitchChanged = time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC)

// stateFor returns the state of one slicing of a project (model "" = as it
// is, else switched as sw says) and queues it when needed.
func (m *Manager) stateFor(p *store.Project, f store.ProjectFile, model string, sw *Switch) *SliceState {
	s := m.slicing
	var meta Meta
	_ = json.Unmarshal(f.Meta, &meta)
	key := sliceKey{f.ID, squash(model)}
	kind, stamp := m.SlicerFor(meta.App, meta.PrinterModel), time.Time{}
	if model != "" {
		kind, stamp = m.switchSlicer(model), m.presetStamp()
		if kind == "bambu" && stamp.Before(bambuSwitchChanged) {
			stamp = bambuSwitchChanged
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sw != nil && !sw.OK() {
		c := *sw
		st := &SliceState{State: "cannot", Error: sw.Text, Switch: &c, source: f.ModTime, stamp: stamp, At: time.Now()}
		s.state[key] = st
		return copyState(st)
	}
	st := s.state[key]
	// "cannot" of another model is worked out from the presets each time; of
	// its own model it is what the slicing found.
	if st != nil && (st.State != "cannot" || model == "") && st.source.Equal(f.ModTime) && st.stamp.Equal(stamp) && st.Slicer == kind {
		return copyState(st) // queued, slicing, done, failed or cannot for this version
	}
	var swc *Switch
	if sw != nil {
		c := *sw
		swc = &c
	}
	// A cache from an earlier run of the server is used when it is newer than
	// the project (and the presets) and made by the same slicer.
	dir := m.cacheDir(p, f.ID, model)
	// A multi-colour Bambu Studio slicing made before the colour check is made again.
	checked := kind != "bambu" || len(meta.Filaments) < 2 || readColourCheck(dir) != nil
	if info, err := os.Stat(filepath.Join(dir, outputsFile)); err == nil && !info.ModTime().Before(f.ModTime) &&
		!info.ModTime().Before(stamp) && cachedSlicer(dir, meta.App) == kind && checked {
		target := meta.PrinterModel
		if model != "" {
			target = model
		}
		if outs, out, err := readOutputs(dir, f); err == nil && (outs[0].Plate == 0) == wantsSliced3MF(target) {
			st = &SliceState{State: "done", Slicer: kind, Switch: swc, source: f.ModTime, stamp: stamp, outputs: outs, meta: out,
				Colours: readColourCheck(dir)}
			if model == "" {
				found, ok := readFindings(dir)
				if st.Findings = found; !ok {
					// Sliced before the farm looked for problems.
					select {
					case s.queue <- sliceJob{projectID: p.ID, fileID: f.ID, path: f.Path, check: true}:
					default:
					}
				}
			}
			s.state[key] = st
			return copyState(st)
		}
	}
	st = &SliceState{State: "queued", Slicer: kind, Switch: swc, source: f.ModTime, stamp: stamp, At: time.Now()}
	s.state[key] = st
	select {
	case s.queue <- sliceJob{projectID: p.ID, fileID: f.ID, path: f.Path, model: model}:
	default:
		st.State, st.Error = "failed", "too many files waiting to be sliced"
	}
	return copyState(st)
}

// wantsSliced3MF tells the printer models that print sliced 3MF files (Bambu
// Lab); the others print G-code.
func wantsSliced3MF(model string) bool { return strings.HasPrefix(squash(model), "bambulab") }

// cachedSlicer is the slicer that made a cache (older caches: the project's own).
func cachedSlicer(dir, app string) string {
	if b, err := os.ReadFile(filepath.Join(dir, slicerFile)); err == nil {
		return strings.TrimSpace(string(b))
	}
	return slicer.ForApp(app)
}

func copyState(s *SliceState) *SliceState {
	c := *s
	return &c
}

// Estimate returns what the background slicing found for a slicer project,
// as it is (model "" or its own model) or switched to a printer model: its
// state, the cached print files and their data (nil until done).
func (m *Manager) Estimate(f store.ProjectFile, model string) (*SliceState, []Output, *Meta) {
	if m.slicing == nil {
		return nil, nil, nil
	}
	key := sliceKey{file: f.ID}
	if model != "" && !SameModel(PrinterModel(f), model) {
		key.model = squash(model)
	}
	m.slicing.mu.Lock()
	defer m.slicing.mu.Unlock()
	st := m.slicing.state[key]
	if st == nil {
		return nil, nil, nil
	}
	return copyState(st), st.outputs, st.meta
}

// Reslice forgets the cached slicing of a file so that it is sliced again.
func (m *Manager) Reslice(ctx context.Context, p *store.Project, fileID int64) error {
	if m.slicing == nil {
		return fmt.Errorf("slicing is off")
	}
	f, _, err := m.FilePath(ctx, p, fileID)
	if err != nil {
		return err
	}
	if f.Kind != FileSlicer {
		return fmt.Errorf("only slicer projects are sliced")
	}
	m.forgetSlice(p, fileID)
	_, err = m.Sync(ctx, p)
	return err
}

// forgetSlice drops the states and the caches of a file.
func (m *Manager) forgetSlice(p *store.Project, fileID int64) {
	if m.slicing != nil {
		m.slicing.mu.Lock()
		for k := range m.slicing.state {
			if k.file == fileID {
				delete(m.slicing.state, k)
			}
		}
		for k := range m.slicing.layouts {
			if k.file == fileID {
				delete(m.slicing.layouts, k)
			}
		}
		m.slicing.mu.Unlock()
	}
	_ = os.RemoveAll(m.cacheDir(p, fileID, ""))
	if dirs, err := filepath.Glob(filepath.Join(m.Dir(p), farmDir, "cache", fmt.Sprintf("%d-*", fileID))); err == nil {
		for _, d := range dirs {
			_ = os.RemoveAll(d)
		}
	}
}

func (m *Manager) setSlice(key sliceKey, source time.Time, fn func(*SliceState)) {
	m.slicing.mu.Lock()
	defer m.slicing.mu.Unlock()
	if st := m.slicing.state[key]; st != nil && st.source.Equal(source) {
		fn(st)
	}
}

// backgroundChanges are the changes a project is sliced with in the
// background: switched to model ("" = its own), placed where the nozzles reach.
func (m *Manager) backgroundChanges(p *store.Project, f store.ProjectFile, model string) Changes {
	var ch Changes
	if model != "" {
		ch.Switch = m.SwitchFor(p, f, model)
	}
	if ch.Switch == nil {
		// On its own model: the plates go where the nozzles reach (H2D).
		ch.Place = true
		if m.amsNozzles != nil {
			ch.Prefer = m.amsNozzles(PrinterModel(f))
		}
	}
	return ch
}

// sliceOne slices a project in the background, as it is or switched to j.model.
func (m *Manager) sliceOne(ctx context.Context, j sliceJob) {
	p, err := m.store.GetProject(ctx, j.projectID)
	if err != nil {
		return // the project is gone
	}
	f, _, err := m.FilePath(ctx, p, j.fileID)
	if err != nil {
		return // the file is gone
	}
	key, src := sliceKey{f.ID, squash(j.model)}, f.ModTime
	ch := m.backgroundChanges(p, f, j.model)
	if sw := ch.Switch; sw != nil && !sw.OK() {
		m.setSlice(key, src, func(s *SliceState) { s.State, s.Error, s.Switch = "cannot", sw.Text, sw })
		return
	}
	m.setSlice(key, src, func(s *SliceState) { s.State, s.At = "slicing", time.Now() })
	work, outs, res, colours, err := m.slice(ctx, p, f, "slice", ch)
	if err != nil {
		_ = os.RemoveAll(work)
		if ctx.Err() == nil && j.model == "" {
			if sw := ownMisfit(MetaOf(f)); sw != nil {
				// Nothing went wrong: it prints on the models it fits.
				m.log.Info("project does not fit on its own printer model", "project", p.Code, "file", f.Path, "text", sw.Text)
				m.setSlice(key, src, func(s *SliceState) {
					s.State, s.Error, s.Log, s.Switch, s.Findings, s.At = "cannot", sw.Text, "", sw, nil, time.Now()
				})
				return
			}
		}
		state := "failed"
		if errors.Is(err, slicer.ErrNoSlicer) {
			state = "no_slicer"
		}
		var found []Finding
		var fail *slicer.Failure
		if j.model == "" && errors.As(err, &fail) {
			found = findIssues(filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)), MetaOf(f), err, nil)
		}
		m.log.Warn("slicing failed", "project", p.Code, "file", f.Path, "for", j.model, "err", err)
		m.setSlice(key, src, func(s *SliceState) {
			s.State, s.Error, s.Log, s.At = state, err.Error(), res.Log, time.Now()
			s.Findings = found
		})
		return
	}
	var found []Finding
	if j.model == "" {
		found = findIssues(filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)), MetaOf(f), nil, append(res.Messages, fileWarnings(outs)...))
		writeFindings(work, found)
	}
	_ = os.WriteFile(filepath.Join(work, slicerFile), []byte(res.Slicer), 0o644)
	// The new run replaces the cache.
	dir := m.cacheDir(p, f.ID, j.model)
	_ = os.RemoveAll(dir)
	_ = os.MkdirAll(filepath.Dir(dir), 0o755)
	if err := os.Rename(work, dir); err != nil {
		_ = os.RemoveAll(work)
		m.setSlice(key, src, func(s *SliceState) { s.State, s.Error = "failed", err.Error() })
		return
	}
	outs, meta, err := readOutputs(dir, f)
	if err != nil {
		m.setSlice(key, src, func(s *SliceState) { s.State, s.Error = "failed", err.Error() })
		return
	}
	m.log.Info("sliced", "project", p.Code, "file", f.Path, "for", j.model, "outputs", len(outs),
		"took", res.Took.Round(time.Millisecond))
	m.setSlice(key, src, func(s *SliceState) {
		s.State, s.Error, s.Log, s.Slicer, s.At = "done", "", "", res.Slicer, time.Now()
		s.outputs, s.meta, s.Colours, s.Findings = outs, meta, colours, found
	})
}

// slice runs the slicer on a project file into a new folder under
// <project>/.farm/<kind>/ and writes the list of outputs there.
// ch are changes made to a copy of the project before slicing (see Prepare).
func (m *Manager) slice(ctx context.Context, p *store.Project, f store.ProjectFile, kind string,
	ch Changes) (string, []Output, slicer.Result, *ColourCheck, error) {
	if m.slicing == nil {
		return "", nil, slicer.Result{}, nil, fmt.Errorf("slicing is off")
	}
	in := filepath.Join(m.Dir(p), filepath.FromSlash(f.Path))
	meta, _ := Read(in)
	use := m.SlicerFor(meta.App, meta.PrinterModel)
	to := ""
	if ch.Switch != nil {
		use, to = m.switchSlicer(ch.Switch.Model), ch.Switch.Model
	}
	// Flushing volumes for spools of other colours and for a project switched
	// to another model: Bambu Studio's flush data, for a project Bambu Studio slices.
	ch.FlushDir = ""
	if use == "bambu" && (len(ch.Colours) > 0 || ch.Switch != nil) && m.slicing.paths.BambuStudio != "" {
		ch.FlushDir = filepath.Join(filepath.Dir(m.slicing.paths.BambuStudio), "resources", "flush")
	}
	// A print reuses what the background slicing found on the colours of this
	// version of the project: where Bambu Studio did not agree with OrcaSlicer,
	// OrcaSlicer slices it right away. Where they agreed, the new print file is
	// compared with the background one below: the print may use the nozzles in
	// another way, and Bambu Studio may get that wrong.
	var colours, agreed *ColourCheck
	if use == "bambu" && kind == "send" {
		if c := m.colourHint(f, to); c.Usable() {
			if c.State == "fixed" {
				colours, use = c, "orca"
			} else {
				agreed = c
			}
		}
	}
	work := filepath.Join(m.Dir(p), farmDir, kind, fmt.Sprintf("%d_%d", f.ID, time.Now().UnixNano()))
	m.log.Info("slicing", "project", p.Code, "file", f.Path, "slicer", use, "for", kind, "switch_to", to,
		"nozzles", ch.Nozzles, "plate", ch.BedType, "colours", ch.Colours)
	if !ch.Empty() {
		fixed := work + "_in.3mf"
		if err := os.MkdirAll(filepath.Dir(fixed), 0o755); err != nil {
			return work, nil, slicer.Result{}, nil, err
		}
		if err := Prepare(in, fixed, ch); err != nil {
			return work, nil, slicer.Result{}, nil, fmt.Errorf("preparing the project: %w", err)
		}
		defer os.Remove(fixed)
		in = fixed
	}
	if ch.Copies > 1 || len(ch.Counts) > 0 {
		laid := work + "_laid.3mf"
		defer os.Remove(laid)
		fits, _, err := m.arrangeCopies(ctx, use, in, laid, ch.Copies, ch.Counts)
		if err != nil {
			return work, nil, slicer.Result{}, nil, fmt.Errorf("laying out %d copies: %w", ch.Copies, err)
		}
		if !fits {
			return work, nil, slicer.Result{}, nil, fmt.Errorf("%w: %d copies", ErrNoRoom, ch.Copies)
		}
		in = laid
	}
	only := 0 // the one plate to slice
	if len(ch.Parts) > 0 {
		some := work + "_parts.3mf"
		defer os.Remove(some)
		if err := keepParts(in, some, ch.PartPlate, ch.Parts); err != nil {
			return work, nil, slicer.Result{}, nil, err
		}
		in, only = some, ch.PartPlate
	}
	base := Slug(outputBase(f.Path))
	if base == "" {
		base = "print"
	}
	if to != "" {
		if code := modelCode(to); code != "" {
			base += "_" + code
		}
	}
	target := meta.PrinterModel
	if to != "" {
		target = to
	}
	res, err := slicer.SlicePlate(ctx, m.slicing.paths, use, in, work, base, wantsSliced3MF(target), only)
	if err != nil {
		var fail *slicer.Failure
		if use == "bambu" && kind != "send" && errors.As(err, &fail) && fail.Code == codeSlicing && len(fail.Reasons) == 0 {
			fail.Reasons = m.orcaReasons(ctx, in, work, base, wantsSliced3MF(target))
		}
		return work, nil, res, nil, err
	}
	if colours != nil && colours.State == "fixed" {
		res.Slicer = "bambu" // the slicer asked for; OrcaSlicer stands in for it
	}
	var outs []Output
	keep := map[string]bool{}
	for _, o := range res.Outputs {
		outs = append(outs, Output{Name: filepath.Base(o.Path), Plate: o.Plate})
		keep[filepath.Base(o.Path)] = true
	}
	// Only the print files stay (the slicer leaves loose plate G-code and its report).
	if entries, err := os.ReadDir(work); err == nil {
		for _, e := range entries {
			if !keep[e.Name()] {
				_ = os.RemoveAll(filepath.Join(work, e.Name()))
			}
		}
	}
	b, _ := json.Marshal(outs)
	if err := os.WriteFile(filepath.Join(work, outputsFile), b, 0o644); err != nil {
		return work, nil, res, nil, err
	}
	outs, _, err = readOutputs(work, f)
	if err == nil && colours == nil && use == "bambu" && len(meta.Filaments) > 1 {
		if agreed != nil && m.likeBackground(f, to, outs) {
			colours = agreed
		} else {
			colours, outs, err = m.checkColours(ctx, p, f, in, work, base, wantsSliced3MF(target), only, outs)
		}
	}
	if err == nil && only > 0 {
		err = checkParts(outs, only)
	} else if err == nil && ch.Switch != nil {
		err = checkSwitched(outs, f)
	}
	if err == nil && (ch.Copies > 1 || len(ch.Counts) > 0) {
		err = checkCopies(outs, f, ch.Copies, ch.Counts)
	}
	if err == nil && colours != nil {
		b, _ := json.Marshal(colours)
		_ = os.WriteFile(filepath.Join(work, coloursFile), b, 0o644)
	}
	return work, outs, res, colours, err
}

// orcaReasons asks OrcaSlicer why a project cannot be sliced: Bambu Studio
// often says only that it failed, OrcaSlicer fails the same way with a reason.
func (m *Manager) orcaReasons(ctx context.Context, in, work, base string, sliced3MF bool) []string {
	if m.slicing.paths.OrcaSlicer == "" {
		return nil
	}
	dir := work + "_why"
	defer os.RemoveAll(dir)
	_, err := slicer.Slice(ctx, m.slicing.paths, "orca", in, dir, base, sliced3MF)
	var fail *slicer.Failure
	if errors.As(err, &fail) {
		return fail.Reasons
	}
	return nil
}

// SliceNow slices a slicer project for sending it to a printer, into a new
// folder the caller removes afterwards, with the changes the printer needs
// (nozzles of the filaments, plate type).
func (m *Manager) SliceNow(ctx context.Context, p *store.Project, f store.ProjectFile,
	ch Changes) (string, []Output, error) {
	work, outs, res, _, err := m.slice(ctx, p, f, "send", ch)
	if err != nil {
		_ = os.RemoveAll(work)
		if res.Log != "" {
			m.log.Warn("slicing for a print failed", "project", p.Code, "file", f.Path, "log", res.Log)
		}
		return "", nil, err
	}
	return work, outs, nil
}

// metasFile keeps what was read from the print files of a slicing folder:
// reading them all again took the farm most of a minute at every start.
const metasFile = "metas.json"

type keptMeta struct {
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
	Meta    Meta      `json:"meta"`
}

// readMetas fills in path and Meta of the print files in dir, from metasFile
// for those that have not changed since.
func readMetas(dir string, outs []Output) {
	file := filepath.Join(dir, metasFile)
	kept := map[string]keptMeta{}
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &kept) != nil {
		kept = map[string]keptMeta{}
	}
	now := map[string]keptMeta{}
	changed := false
	for i := range outs {
		o := &outs[i]
		o.Path = filepath.Join(dir, o.Name)
		info, err := os.Stat(o.Path)
		if err != nil {
			o.Meta, _ = Read(o.Path) // says what is wrong
			continue
		}
		k, ok := kept[o.Name]
		if !ok || k.Meta.V != MetaVersion || k.Size != info.Size() || !k.ModTime.Equal(info.ModTime()) {
			k = keptMeta{Size: info.Size(), ModTime: info.ModTime().UTC()}
			k.Meta, _ = Read(o.Path)
			changed = true
		}
		o.Meta = k.Meta
		if k.Meta.Error == "" {
			now[o.Name] = k
		}
	}
	if !changed || len(now) == 0 {
		return
	}
	if b, err := json.Marshal(now); err == nil {
		// A half-written file is not readable JSON and is made again.
		_ = os.WriteFile(file, b, 0o644)
	}
}

// readOutputs reads the print files listed in a slicing folder, and sums them
// up as one Meta with every plate (the objects of each plate come from the
// slicer project, as G-code does not list them).
func readOutputs(dir string, f store.ProjectFile) ([]Output, *Meta, error) {
	b, err := os.ReadFile(filepath.Join(dir, outputsFile))
	if err != nil {
		return nil, nil, err
	}
	var outs []Output
	if err := json.Unmarshal(b, &outs); err != nil || len(outs) == 0 {
		return nil, nil, ErrNotSliced
	}
	var project Meta
	_ = json.Unmarshal(f.Meta, &project)
	objects := map[int][]string{}
	for _, pl := range project.Plates {
		objects[pl.Index] = pl.Objects
	}
	readMetas(dir, outs)
	sort.Slice(outs, func(i, j int) bool { return outs[i].Plate < outs[j].Plate })

	var sum Meta
	if len(outs) == 1 && outs[0].Plate == 0 {
		sum = outs[0].Meta // one .gcode.3mf with every plate
	} else {
		sum = outs[0].Meta
		sum.Plates, sum.GcodePlates, sum.TimeS, sum.WeightG, sum.FilamentChanges = nil, nil, 0, 0, 0
		for _, o := range outs {
			n := o.Plate
			if n == 0 {
				n = 1
			}
			sum.Plates = append(sum.Plates, Plate{Index: n, TimeS: o.Meta.TimeS, WeightG: o.Meta.WeightG,
				Filaments: o.Meta.Filaments, FilamentChanges: o.Meta.FilamentChanges})
			sum.GcodePlates = append(sum.GcodePlates, n)
			sum.TimeS += o.Meta.TimeS
			sum.WeightG += o.Meta.WeightG
			sum.FilamentChanges += o.Meta.FilamentChanges
		}
	}
	for i := range sum.Plates {
		if len(sum.Plates[i].Objects) == 0 {
			sum.Plates[i].Objects = objects[sum.Plates[i].Index]
		}
	}
	if sum.PrinterModel == "" {
		sum.PrinterModel = project.PrinterModel
	}
	return outs, &sum, nil
}

// checkSwitched makes sure that slicing a project switched to another printer
// kept every object: the slicer leaves out objects that stand outside the bed
// without failing.
func checkSwitched(outs []Output, f store.ProjectFile) error {
	var project Meta
	_ = json.Unmarshal(f.Meta, &project)
	// What every sliced plate prints.
	printed := map[int]map[string]bool{}
	for _, o := range outs {
		if o.Plate == 0 {
			// One sliced 3MF with every plate: its slice_info lists the objects.
			for _, pl := range o.Meta.Plates {
				names := map[string]bool{}
				for _, n := range pl.Objects {
					names[objectKey(n)] = true
				}
				printed[pl.Index] = names
			}
			continue
		}
		names, err := printedObjects(o.Path)
		if err != nil {
			return err
		}
		printed[o.Plate] = names
	}
	for _, pl := range project.Plates {
		if len(pl.Objects) == 0 {
			continue
		}
		names, ok := printed[pl.Index]
		if !ok {
			return fmt.Errorf("plate %d was not sliced: its objects do not fit on this printer", pl.Index)
		}
		if len(names) == 0 {
			continue // the print file does not name its objects: nothing to compare
		}
		for _, n := range pl.Objects {
			if !names[objectKey(n)] {
				return fmt.Errorf("plate %d: %q was left out by the slicer: it does not fit on this printer", pl.Index, n)
			}
		}
	}
	return nil
}

// objectKey compares object names across the ways slicers write them: Klipper
// labels turn spaces and other characters into "_" ("My part" -> "My_part").
func objectKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// klipperLabel is the suffix OrcaSlicer adds to Klipper object labels.
var klipperLabel = regexp.MustCompile(`_id_\d+_copy_\d+$`)

// printedObjects lists the objects a G-code prints (keys from objectKey):
// "; printing object <name> id:N copy C" (Bambu style) or, for Klipper
// printers, "EXCLUDE_OBJECT_DEFINE NAME=<name>_id_N_copy_C".
func printedObjects(file string) (map[string]bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	const prefix = "; printing object "
	const define = "EXCLUDE_OBJECT_DEFINE NAME="
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, prefix):
			name := strings.TrimPrefix(line, prefix)
			if i := strings.LastIndex(name, " id:"); i >= 0 {
				name = name[:i]
			}
			out[objectKey(name)] = true
		case strings.HasPrefix(line, define):
			name := strings.TrimPrefix(line, define)
			if i := strings.IndexByte(name, ' '); i >= 0 {
				name = name[:i]
			}
			out[objectKey(klipperLabel.ReplaceAllString(name, ""))] = true
		}
	}
	return out, sc.Err()
}
