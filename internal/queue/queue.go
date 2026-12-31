// Package queue is the print queue: tasks (a variant of a product, every plate
// printed a number of times) waiting for printers. A task names no printer and
// no slots: for every task the queue lists the free printers it may go to,
// checked (model, filament, nozzle), and a person chooses where to start it
// (and, under the colour rule "manual", which slots to use). The plate is
// sliced at start. A finished print counts the plate as done, so nothing is
// printed more often than asked.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/launch"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Queue is the print queue.
type Queue struct {
	log      *slog.Logger
	store    *store.Store
	projects *projects.Manager
	sender   *launch.Sender
	hub      *hub.Hub

	startMu sync.Mutex // one start at a time reserves its copy
	mu      sync.Mutex
	synced  map[int64]syncedFiles   // project -> its files, read not long ago
	pending []pending               // prints sent, not seen starting yet
	waiting map[string]waitingPrint // prepared prints waiting for confirmation, by id
}

type syncedFiles struct {
	files []projects.File
	at    time.Time
}

// pending is a print the queue sent: it counts as printing until the printer
// reports the job, so the same copy is never offered twice.
type pending struct {
	printerID string
	task      int64
	plate     int
	pieces    int   // pieces on the plate of a serial task (0 = ordinary)
	counts    []int // of them, of every kind of a mixed task
	at        time.Time
	waiting   string // id of the prepared print waiting for confirmation: kept until then
}

// pendingFor is how long a sent print counts while the printer has not started it.
const pendingFor = 5 * time.Minute

// resyncAfter is how often the files of a project are read from its folder again.
const resyncAfter = 30 * time.Second

// New creates the queue.
func New(log *slog.Logger, st *store.Store, pm *projects.Manager, sender *launch.Sender, h *hub.Hub) *Queue {
	return &Queue{log: log, store: st, projects: pm, sender: sender, hub: h, synced: map[int64]syncedFiles{},
		waiting: map[string]waitingPrint{}}
}

// Errors of queue actions.
var (
	ErrNoFiles      = errors.New("the variant has no slicer project for a printer")
	ErrNothing      = errors.New("every copy of this plate is printed or printing")
	ErrNotActive    = errors.New("the task is paused or done")
	ErrNotAllowed   = errors.New("the product may not be printed on this printer")
	ErrNoPlate      = errors.New("the task has no such plate")
	ErrPrinting     = errors.New("plates of the task are printing now")
	ErrPrinterTaken = errors.New("a print was just sent to this printer")
	ErrQuiet        = errors.New("the print would run into the quiet hours, and its series may not print in them")
	ErrInput        = errors.New("bad task")
	ErrCannotSwitch = errors.New("the variant cannot be printed on this printer model")
)

// files returns the files of a project, read from its folder at most every
// resyncAfter (reading also starts the background slicing for estimates).
func (q *Queue) files(ctx context.Context, p *store.Project) ([]projects.File, error) {
	q.mu.Lock()
	c, ok := q.synced[p.ID]
	q.mu.Unlock()
	if ok && time.Since(c.at) < resyncAfter {
		return c.files, nil
	}
	files, err := q.projects.Sync(ctx, p)
	if err != nil {
		return nil, err
	}
	q.mu.Lock()
	q.synced[p.ID] = syncedFiles{files: files, at: time.Now()}
	q.mu.Unlock()
	return files, nil
}

// variantFiles are the printable slicer projects of a variant, one per
// printer model: the one that slices (estimate ready) before one that is
// still waiting, before one that failed; then by path.
func variantFiles(files []projects.File, variant string) []projects.File {
	rank := func(f projects.File) int {
		switch {
		case f.Slice == nil:
			return 1
		case f.Slice.State == "done":
			return 0
		case f.Slice.State == "queued" || f.Slice.State == "slicing":
			return 1
		}
		return 2
	}
	files = append([]projects.File(nil), files...)
	sort.SliceStable(files, func(i, j int) bool {
		if ri, rj := rank(files[i]), rank(files[j]); ri != rj {
			return ri < rj
		}
		return files[i].Path < files[j].Path
	})
	var out []projects.File
	seen := map[string]bool{}
	for _, f := range files {
		if f.Kind != projects.FileSlicer || f.Variant != variant || !projects.Printable(f.ProjectFile) {
			continue
		}
		m := strings.ToLower(projects.PrinterModel(f.ProjectFile))
		if seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, f)
	}
	return out
}

// modelFile is how a printer model prints a variant: with the slicer project
// made for it, or with one made for another model switched to it.
type modelFile struct {
	model    string
	file     projects.File
	switched bool
	// problem is why no project of the variant can be switched to this model
	// ("" = it can be printed).
	problem string
	cannot  bool // the problem is no failure: too big, or locked to another model
	plates  []projects.PlateInfo
	// copies of the project the farm lays out on the plate (0 or 1 = its own
	// layout); the times and weights of plates are then of all of them.
	copies int
	layout projects.Layout // with copies > 1
	// mix: the project holds several kinds of product (a mixed task). copies,
	// layout and the pieces of the plan then count whole sets of them.
	mix *projects.Mix
}

// variantModels lists, for every printer model of the variant's projects and
// every other farm model they are switched to, the project it prints with.
func variantModels(files []projects.File, variant string, pm *projects.Manager) []modelFile {
	vf := variantFiles(files, variant)
	var out []modelFile
	for _, f := range vf {
		mf := modelFile{model: projects.PrinterModel(f.ProjectFile), file: f, plates: platesOf(pm, f)}
		switch {
		case f.Slice == nil:
		case f.Slice.State == "cannot":
			mf.problem, mf.cannot = f.Slice.Error, true
		case f.Slice.State == "failed":
			mf.problem = sliceFailed(mf.model, f.Slice.Error)
		}
		out = append(out, mf)
	}
	have := func(model string) int {
		for i, mf := range out {
			if projects.SameModel(mf.model, model) {
				return i
			}
		}
		return -1
	}
	for _, f := range vf {
		for _, ms := range f.Models {
			i := have(ms.Model)
			if i >= 0 && out[i].problem == "" {
				continue // made for it, or switched from an earlier project
			}
			mf := modelFile{model: ms.Model, file: f, switched: true}
			switch {
			case ms.Slice == nil:
			case ms.Slice.State == "cannot":
				mf.problem, mf.cannot = ms.Slice.Error, true
			case ms.Slice.State == "failed":
				mf.problem = sliceFailed(ms.Model, ms.Slice.Error)
			}
			if ms.Estimate != nil {
				mf.plates = projects.PlatesOf(*ms.Estimate)
			} else {
				mf.plates = platesOf(pm, f)
			}
			if i >= 0 {
				if mf.problem == "" {
					out[i] = mf
				}
				continue
			}
			out = append(out, mf)
		}
	}
	return out
}

// printsNowhere tells that no printer model of the farm can print a task. Not
// fitting on some of them is nothing to report: it goes to the others.
func printsNowhere(models []modelFile, farm []string) bool {
	checked := false
	for _, model := range farm {
		mf, ok := fileFor(models, model)
		if !ok || !mf.cannot {
			return false
		}
		checked = true
	}
	return checked
}

// sliceFailed is the problem of a model whose slicing failed: the farm would
// slice the same way at start, so the queue does not offer it.
func sliceFailed(model, err string) string {
	s := "slicing for " + model + " failed"
	if err != "" {
		s += ": " + err
	}
	return s
}

func platesOf(pm *projects.Manager, f projects.File) []projects.PlateInfo {
	if pm == nil {
		return projects.PlatesOf(metaOf(f))
	}
	return pm.Plates(f)
}

func metaOf(f projects.File) projects.Meta {
	if f.Estimate != nil {
		return *f.Estimate
	}
	var m projects.Meta
	_ = json.Unmarshal(f.Meta, &m)
	return m
}

func fileFor(models []modelFile, model string) (modelFile, bool) {
	for _, mf := range models {
		if projects.SameModel(mf.model, model) {
			return mf, true
		}
	}
	return modelFile{}, false
}

// TaskInput is a new task or a change of one.
type TaskInput struct {
	ProjectID int64  `json:"project_id"`
	Variant   string `json:"variant"`
	Name      string `json:"name"`
	Sets      int    `json:"sets"`
	Colors    string `json:"colors"`
	Notes     string `json:"notes"`
	Status    string `json:"status"`
	// ResetColors forgets the colours fixed under the rule "same" (Update).
	ResetColors bool `json:"reset_colors,omitempty"`
	// Night keeps the long plates for the night window; nil keeps it (Update).
	Night *bool `json:"night,omitempty"`
	// Pieces makes a new task a serial one: this many good pieces of every
	// plate (Sets is then not used). PerPlate is how many pieces one print
	// gives: plate -> printer model of the slicer project -> pieces.
	Pieces   int                    `json:"pieces,omitempty"`
	PerPlate map[int]map[string]int `json:"per_plate,omitempty"`
	// AutoCopies and Spare of a serial task: see store.Task.
	AutoCopies int `json:"auto_copies,omitempty"`
	Spare      int `json:"spare,omitempty"`
}

// validColors is the colour rule of a task: "manual", "same", "one" or else "file".
func validColors(c string) string {
	if c == store.ColorsManual || c == store.ColorsSame || c == store.ColorsOne {
		return c
	}
	return store.ColorsFile
}

// Create adds a task: every plate of the variant (all printer models share
// the plate numbers) printed in.Sets times.
func (q *Queue) Create(ctx context.Context, in TaskInput) (*store.Task, error) {
	if in.Pieces > 0 { // serial printing is always a series
		s, err := q.CreateSeries(ctx, SeriesInput{Name: in.Name, Notes: in.Notes, Rows: []TaskInput{in}})
		if err != nil {
			return nil, err
		}
		return s[0], nil
	}
	t, p, err := q.newTask(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := q.store.CreateTask(ctx, t); err != nil {
		return nil, err
	}
	q.log.Info("task added", "task", t.ID, "project", p.Code, "variant", t.Variant, "plates", len(t.Plates), "sets", t.Sets)
	return t, nil
}

// newTask checks the input of a new task and makes the task (not saved yet).
func (q *Queue) newTask(ctx context.Context, in TaskInput) (t *store.Task, p *store.Project, err error) {
	if in.Pieces < 0 || in.Pieces > maxPieces {
		return nil, nil, fmt.Errorf("%w: pieces must be 1 to %d", ErrInput, maxPieces)
	}
	if err := checkPerPlate(in.PerPlate); err != nil {
		return nil, nil, err
	}
	if in.AutoCopies < 0 || in.AutoCopies > maxPieces || in.Spare < 0 || in.Spare > maxSpare {
		return nil, nil, fmt.Errorf("%w: the copies on a plate must be 0 to %d, the spare 0 to %d %%", ErrInput, maxPieces, maxSpare)
	}
	if in.Pieces > 0 {
		in.Sets, in.Night = 1, nil // one print kind: nothing to keep for the night
	}
	if in.Sets < 1 || in.Sets > 10000 {
		return nil, nil, fmt.Errorf("%w: sets must be 1 to 10000", ErrInput)
	}
	p, err = q.store.GetProject(ctx, in.ProjectID)
	if err != nil {
		return nil, nil, err
	}
	q.mu.Lock()
	delete(q.synced, p.ID) // read the folder now
	q.mu.Unlock()
	files, err := q.files(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	vf := variantFiles(files, in.Variant)
	if len(vf) == 0 {
		return nil, nil, ErrNoFiles
	}
	plates := map[int]bool{}
	for _, f := range vf {
		for _, pl := range platesOf(q.projects, f) {
			plates[pl.Index] = true
		}
	}
	if in.Pieces > 0 && in.AutoCopies > 0 && len(plates) != 1 {
		return nil, nil, fmt.Errorf("%w: the farm lays out only projects with one plate, this one has %d", ErrInput, len(plates))
	}
	t = &store.Task{ProjectID: p.ID, Variant: in.Variant, Name: strings.TrimSpace(in.Name), Sets: in.Sets,
		Colors: validColors(in.Colors), Notes: strings.TrimSpace(in.Notes), Night: in.Night != nil && *in.Night, Pieces: in.Pieces}
	if in.Pieces > 0 {
		t.AutoCopies, t.Spare = in.AutoCopies, in.Spare
	}
	for i := range plates {
		tp := store.TaskPlate{Plate: i, Copies: in.Sets}
		if in.Pieces > 0 {
			tp.Copies, tp.PerPlate = in.Pieces, in.PerPlate[i]
		}
		t.Plates = append(t.Plates, tp)
	}
	sort.Slice(t.Plates, func(i, j int) bool { return t.Plates[i].Plate < t.Plates[j].Plate })
	return t, p, nil
}

// Update changes the name, notes, colour rule and state (active or paused).
// The colour rule is fixed once the task is started: its plates already
// printed followed it, so the others must too. No rule given keeps it.
func (q *Queue) Update(ctx context.Context, id int64, in TaskInput) error {
	t, err := q.store.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if c := validColors(in.Colors); in.Colors != "" && c != t.Colors {
		printing, err := q.printing(ctx)
		if err != nil {
			return err
		}
		started, err := q.started(ctx, *t, printing[t.ID])
		if err != nil {
			return err
		}
		if started {
			return fmt.Errorf("%w: the colour rule cannot change once a plate of the task was started", ErrInput)
		}
		t.Colors = c
	}
	t.Name, t.Notes = strings.TrimSpace(in.Name), strings.TrimSpace(in.Notes)
	if in.Night != nil {
		t.Night = *in.Night
	}
	switch in.Status {
	case store.TaskActive, store.TaskPaused:
		if t.Status != store.TaskDone {
			t.Status = in.Status
		}
	case "":
	default:
		return fmt.Errorf("%w: status is active or paused", ErrInput)
	}
	if in.ResetColors {
		if err := q.store.ClearTaskColors(ctx, id); err != nil {
			return err
		}
		q.log.Info("task colours reset", "task", id)
	}
	if t.Pieces > 0 && in.PerPlate != nil && len(t.Kinds) == 0 {
		if err := checkPerPlate(in.PerPlate); err != nil {
			return err
		}
		for plate, per := range in.PerPlate {
			if err := q.store.SetTaskPerPlate(ctx, id, plate, per); err != nil {
				return err
			}
		}
		q.log.Info("task pieces per plate", "task", id, "per_plate", in.PerPlate)
	}
	return q.store.UpdateTask(ctx, t)
}

// SetPlate sets by hand how often a plate is needed and how often it came out
// well; the change is recorded with the reason given ("" = none).
func (q *Queue) SetPlate(ctx context.Context, id int64, p store.TaskPlate, reason string) error {
	if p.Copies < 0 || p.Copies > 10000 || p.Done < 0 || p.Done > 10000 {
		return fmt.Errorf("%w: copies and done must be 0 to 10000", ErrInput)
	}
	t, err := q.store.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if len(t.Kinds) > 0 {
		return fmt.Errorf("%w: the task makes several kinds: change the number of a kind", ErrInput)
	}
	e, err := q.store.SetTaskPlate(ctx, id, p, strings.TrimSpace(reason), time.Now())
	if err != nil || e == nil {
		return err
	}
	q.log.Info("task plate set by hand", "task", id, "plate", p.Plate, "copies", fmt.Sprintf("%d->%d", e.CopiesFrom, e.CopiesTo),
		"done", fmt.Sprintf("%d->%d", e.DoneFrom, e.DoneTo), "reason", e.Reason)
	return nil
}

// SetKind sets how many good pieces of a kind (from 1) a mixed task makes.
func (q *Queue) SetKind(ctx context.Context, id int64, kind, pieces int) error {
	if pieces < 0 || pieces > maxPieces {
		return fmt.Errorf("%w: pieces must be 0 to %d", ErrInput, maxPieces)
	}
	if err := q.store.SetTaskKind(ctx, id, kind, pieces); err != nil {
		return err
	}
	q.log.Info("task kind set by hand", "task", id, "kind", kind, "pieces", pieces)
	return nil
}

// PlateEdits returns the changes made by hand to the plates of a task.
func (q *Queue) PlateEdits(ctx context.Context, id int64) ([]store.TaskPlateEdit, error) {
	if _, err := q.store.GetTask(ctx, id); err != nil {
		return nil, err
	}
	return q.store.TaskPlateEdits(ctx, id)
}

// Delete removes a task that has nothing printing.
func (q *Queue) Delete(ctx context.Context, id int64) error {
	printing, err := q.printing(ctx)
	if err != nil {
		return err
	}
	for _, n := range printing[id] {
		if n > 0 {
			return ErrPrinting
		}
	}
	return q.store.DeleteTask(ctx, id)
}

// Order puts the tasks in this order.
func (q *Queue) Order(ctx context.Context, ids []int64) error { return q.store.OrderTasks(ctx, ids) }

// printing counts the running prints of each task plate, with the ones sent
// that the printer has not reported yet. A mixed task also has the pieces of
// its kinds, under the plates -1, -2, ...
func (q *Queue) printing(ctx context.Context) (map[int64]map[int]int, error) {
	out, err := q.store.TaskPrinting(ctx)
	if err != nil {
		return nil, err
	}
	kinds, err := q.store.KindsPrinting(ctx)
	if err != nil {
		return nil, err
	}
	addKinds := func(task int64, counts []int) {
		for i, n := range counts {
			if out[task] == nil {
				out[task] = map[int]int{}
			}
			out[task][-1-i] += n
		}
	}
	for task, counts := range kinds {
		addKinds(task, counts)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	keep := q.pending[:0]
	for _, p := range q.pending {
		if p.waiting == "" && time.Since(p.at) > pendingFor {
			continue
		}
		// The newest job, also when it has ended already: a print stopped right
		// after its start may never be seen open here.
		if j, err := q.store.LastJob(ctx, p.printerID); err == nil && j != nil && j.StartedAt.After(p.at.Add(-time.Second)) {
			if task, _, err := q.store.JobTask(ctx, j.ID); err == nil && task == p.task {
				continue // the printer started it: the job counts now
			}
		}
		keep = append(keep, p)
		if out[p.task] == nil {
			out[p.task] = map[int]int{}
		}
		out[p.task][p.plate] += max(1, p.pieces)
		addKinds(p.task, p.counts)
	}
	q.pending = keep
	return out, nil
}

// KindView is one kind of a mixed task.
type KindView struct {
	store.TaskKind
	Printing int `json:"printing"`
	Left     int `json:"left"` // still to be started
}

// PlateView is one plate of a task.
type PlateView struct {
	store.TaskPlate
	Printing int `json:"printing"`
	Left     int `json:"left"`   // still to be started
	Pieces   int `json:"pieces"` // objects on the plate, 0 = unknown
	// Name is the plate's name in the slicer project ("" = none).
	Name    string  `json:"name,omitempty"`
	TimeS   int     `json:"time_s,omitempty"`
	WeightG float64 `json:"weight_g,omitempty"`
	// Grams is what each filament of the file takes on one copy of the plate.
	Grams []projects.FilamentGrams `json:"grams,omitempty"`
	// Models are the printer models that have a slicer project with this plate.
	Models []string `json:"models"`
	// A serial task (Copies, Done, Printing and Left count pieces): Per is
	// how many pieces one print gives on the first of Models (the one TimeS
	// and Grams are of), PerModel on each, and Extra how many more pieces
	// than asked come out with the prints running and planned.
	Per      int            `json:"per,omitempty"`
	PerModel map[string]int `json:"per_model,omitempty"`
	Extra    int            `json:"extra,omitempty"`
}

// PlateCheck is one plate of a task checked on one printer now.
type PlateCheck struct {
	Plate int           `json:"plate"`
	Check launch.Result `json:"check"`
	// EndAt is when the plate would end if started now (zero = unknown).
	EndAt time.Time `json:"end_at,omitzero"`
	// Pieces is how many pieces the print gives (serial tasks).
	Pieces int `json:"pieces,omitempty"`
	// Copies is what the farm lays out for it (mixed task: sets); pass it to
	// Prepare to get this print.
	Copies int `json:"copies,omitempty"`
	// Counts are the pieces of every kind (mixed task).
	Counts []int `json:"counts,omitempty"`
	// MaxCopies is what fits on the plate, more than the task may need (one
	// kind of product only), CopyTimes the slicer's seconds for 1, 2, ... copies.
	MaxCopies int   `json:"max_copies,omitempty"`
	CopyTimes []int `json:"copy_times,omitempty"`
}

// Candidate is a printer a task may go to (allowed, with a slicer project for
// its model). A free one comes with the check of every plate still to start.
type Candidate struct {
	PrinterID string       `json:"printer_id"`
	Label     string       `json:"label"`
	Name      string       `json:"name"`
	Model     string       `json:"model"`
	State     string       `json:"state"`
	Free      bool         `json:"free"`
	Reason    string       `json:"reason,omitempty"` // why it is not free
	Ready     bool         `json:"ready"`            // some plate passes the check
	Plates    []PlateCheck `json:"plates"`
	// Switched: the variant's project is made for another printer model (From)
	// and is switched to this one.
	Switched bool   `json:"switched,omitempty"`
	From     string `json:"from,omitempty"`
	// CannotPrint: the project cannot be switched to this model (Reason says why).
	CannotPrint bool `json:"cannot_print,omitempty"`
	// Next is the plate the task's plan gives this printer next (0 = none).
	Next int `json:"next,omitempty"`
	// Held: the printer is given to the operator for service (an open
	// service order due today): it takes no print until that is finished.
	Held bool `json:"held,omitempty"`
}

// TaskView is a task with what the queue knows about it.
type TaskView struct {
	store.Task
	Kinds       []KindView  `json:"kinds,omitempty"` // of a mixed task
	Plates      []PlateView `json:"plates"`
	ProjectCode string      `json:"project_code"`
	ProjectName string      `json:"project_name"`
	// ProjectOrder is the shop order number of a one-off order ("" = none).
	ProjectOrder string   `json:"project_order,omitempty"`
	Models       []string `json:"models"` // printer models that can print the variant (own or switched project)
	// Cover is the project file whose picture shows the task (0 = none);
	// CoverTime versions its address.
	Cover     int64  `json:"cover,omitempty"`
	CoverTime string `json:"cover_time,omitempty"`
	// Filaments are the filaments of the slicer project (the first printer model's).
	Filaments []projects.Filament `json:"filaments"`
	Printers  []Candidate         `json:"printers"`
	Problem   string              `json:"problem,omitempty"`
	// Prints are the task's prints now: being sent, printing, or finished and
	// still on the bed.
	Prints []TaskPrint `json:"prints"`
	// Issues are failed or stopped prints of the task not marked as seen.
	Issues []TaskIssue `json:"issues"`
	// Plan is the proposed split of the plates left over the printers (nil
	// when nothing is left to start or no printer can take it).
	Plan *Plan `json:"plan,omitempty"`
	// Due is what is ready by the due time (nil without one still ahead).
	Due *PlanDue `json:"due,omitempty"`
	// Started: a plate was started; the colour rule is fixed from then on.
	Started bool `json:"started"`
	// File is the slicer project of the variant and Slice what is wrong with
	// it (nil: nothing), for repairing it from the queue.
	File  int64                `json:"file,omitempty"`
	Slice *projects.SliceState `json:"slice,omitempty"`
}

// TaskPrint is a print of a task on one printer now.
type TaskPrint struct {
	PrinterID string `json:"printer_id"`
	Label     string `json:"label"`
	Plate     int    `json:"plate"`
	// State: sending (not started yet), printing, paused, on_bed (ended, the
	// bed is not cleared yet).
	State string `json:"state"`
	// Result of a print on the bed: finished, failed, canceled.
	Result string `json:"result,omitempty"`
	// Error is what is wrong with the printer while it prints the task.
	Error string `json:"error,omitempty"`
}

// TaskIssue is a failed or stopped print of a task.
type TaskIssue struct {
	store.TaskJob
	Label string `json:"label"`
}

// Overview is the queue.
type Overview struct {
	Tasks []TaskView `json:"tasks"`
	// Night is the window in which tasks marked "night" start their long plates.
	Night NightWindow `json:"night"`
	// Hours are when a person is at the printers, and the quiet hours.
	Hours FarmHours `json:"hours"`
}

// taskState is a task while the overview is made.
type taskState struct {
	view    *TaskView
	project *store.Project
	models  []modelFile
	allowed map[string]bool
	left    map[int]int // plate -> prints (serial tasks: pieces, mixed: sets) to start
	kinds   []int       // the pieces of every kind to start
	// sizes are the copies to put on a plate started now (see startSizes).
	sizes map[string]map[int]int
}

// TaskName is the name shown for a task: its own, or the product and variant.
func TaskName(t store.Task, p *store.Project) string {
	if t.Name != "" {
		return t.Name
	}
	n := p.Code + " " + p.Name
	if t.Variant != "" {
		n += " / " + t.Variant
	}
	return n
}

// Overview lists the tasks in queue order, each with the printers it may go
// to: free ones checked for every plate still to start, so a person can
// choose where to print it.
func (q *Queue) Overview(ctx context.Context) (*Overview, error) {
	out, _, err := q.overview(ctx)
	return out, err
}

// overview is Overview, with the time until which the plans of all tasks keep
// each printer busy (only printers that have a plan).
func (q *Queue) overview(ctx context.Context) (*Overview, map[string]time.Time, error) {
	tasks, err := q.store.ListTasks(ctx, 20)
	if err != nil {
		return nil, nil, err
	}
	printing, err := q.printing(ctx)
	if err != nil {
		return nil, nil, err
	}
	printers := q.hub.Snapshot()
	sort.Slice(printers, func(i, j int) bool { return lessLabel(printers[i].Label, printers[j].Label) })
	prints, issues := q.taskPrints(ctx, printers)
	paces, err := q.store.PrinterPaces(ctx)
	if err != nil {
		q.log.Warn("printer paces", "err", err)
	}
	now := time.Now()
	nw := q.Night(ctx)
	held := q.held(ctx)
	hours := q.Hours(ctx)
	running, err := q.store.RunningPrints(ctx)
	if err != nil {
		return nil, nil, err
	}
	planned := map[string]time.Time{} // printer -> busy with the plans of the tasks before
	out := &Overview{Tasks: []TaskView{}, Night: nw, Hours: hours}
	for _, t := range tasks {
		s, err := q.taskState(ctx, t, printing[t.ID])
		if ctx.Err() != nil {
			return nil, nil, ctx.Err() // the page is gone; a part of the queue is no answer
		}
		if err != nil {
			q.log.Warn("queue task", "task", t.ID, "err", err)
			continue
		}
		if t.Status != store.TaskDone {
			s.view.Printers = q.candidates(s, printers, held)
			q.planTask(s, printers, paces, planned, now, nw, hours, running)
			s.view.Prints = append(s.view.Prints, prints[t.ID]...)
			s.view.Issues = append(s.view.Issues, issues[t.ID]...)
		}
		out.Tasks = append(out.Tasks, *s.view)
	}
	return out, planned, nil
}

// taskPrints finds, per task, its prints on the printers now (sent, printing,
// on the bed) and its failed prints not marked as seen.
func (q *Queue) taskPrints(ctx context.Context, printers []printer.Status) (map[int64][]TaskPrint, map[int64][]TaskIssue) {
	prints := map[int64][]TaskPrint{}
	issues := map[int64][]TaskIssue{}
	byID := map[string]printer.Status{}
	var bedJobs []int64
	for _, st := range printers {
		byID[st.ID] = st
		if st.BedJob != nil {
			bedJobs = append(bedJobs, st.BedJob.JobID)
		}
	}
	busy := map[string]bool{}
	if open, err := q.store.OpenTaskJobs(ctx); err == nil {
		for _, j := range open {
			st, ok := byID[j.PrinterID]
			if !ok {
				continue
			}
			busy[j.PrinterID] = true
			p := TaskPrint{PrinterID: j.PrinterID, Label: st.Label, Plate: j.Plate, State: "printing", Error: printError(st)}
			if st.State == printer.StatePaused {
				p.State = "paused"
			}
			prints[j.TaskID] = append(prints[j.TaskID], p)
		}
	} else {
		q.log.Warn("queue prints", "err", err)
	}
	q.mu.Lock()
	for _, p := range q.pending {
		if !busy[p.printerID] {
			prints[p.task] = append(prints[p.task], TaskPrint{PrinterID: p.printerID, Label: byID[p.printerID].Label,
				Plate: p.plate, State: "sending"})
		}
	}
	q.mu.Unlock()
	if bed, err := q.store.TaskJobsByID(ctx, bedJobs); err == nil {
		for _, j := range bed {
			st := byID[j.PrinterID]
			if st.BedJob == nil || st.BedJob.JobID != j.JobID {
				continue
			}
			prints[j.TaskID] = append(prints[j.TaskID], TaskPrint{PrinterID: j.PrinterID, Label: st.Label, Plate: j.Plate,
				State: "on_bed", Result: st.BedJob.Result})
		}
	}
	if all, err := q.store.TaskIssues(ctx); err == nil {
		for id, list := range all {
			for _, j := range list {
				issues[id] = append(issues[id], TaskIssue{TaskJob: j, Label: byID[j.PrinterID].Label})
			}
		}
	}
	for _, list := range prints {
		sort.Slice(list, func(i, j int) bool { return lessLabel(list[i].Label, list[j].Label) })
	}
	return prints, issues
}

// printError is what is wrong with a printer now ("" when nothing serious).
func printError(st printer.Status) string {
	if !st.Online {
		return "the printer is offline"
	}
	if st.PrintError != "" && st.PrintErrorLevel == "critical" {
		return orCode(st.PrintErrorText, st.PrintError)
	}
	for _, e := range st.Errors {
		if e.Level == "critical" {
			return orCode(e.Text, e.Code)
		}
	}
	if st.State == printer.StatePaused && st.Stage != "" && strings.HasPrefix(st.Stage, "Paused:") {
		return st.Stage
	}
	return ""
}

func orCode(text, code string) string {
	if text == "" {
		return "error " + code
	}
	return text
}

// sentTo tells whether the queue sent a print to the printer that it has not
// started yet.
func (q *Queue) sentTo(printerID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, p := range q.pending {
		if p.printerID == printerID && (p.waiting != "" || time.Since(p.at) < pendingFor) {
			return true
		}
	}
	return false
}

// SeenIssues marks the failed prints of a task so far as seen.
func (q *Queue) SeenIssues(ctx context.Context, id int64) error {
	return q.store.SetTaskIssuesSeen(ctx, id, time.Now())
}

// lessLabel sorts printer labels by number when they are numbers.
func lessLabel(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

// held maps the printers given to the operator for service today to their
// service order: they take no new print.
func (q *Queue) held(ctx context.Context) map[string]int64 {
	m, err := q.store.ServiceHeld(ctx, store.Today())
	if err != nil {
		q.log.Warn("service orders", "err", err)
		return map[string]int64{}
	}
	return m
}

// freeReason tells why a printer cannot take a print now ("" = it can).
func freeReason(st printer.Status) string {
	switch {
	case !st.Online:
		return "offline"
	case st.State == printer.StatePrinting || st.State == printer.StatePaused || st.State == printer.StatePreparing ||
		st.State == printer.StateCalibrating:
		if st.Job != "" {
			return fmt.Sprintf("%s %s", st.State, st.Job)
		}
		return string(st.State)
	case st.BedJob != nil:
		return "the last print is still on the bed"
	}
	return ""
}

func (q *Queue) taskState(ctx context.Context, t store.Task, printing map[int]int) (*taskState, error) {
	p, err := q.store.GetProject(ctx, t.ProjectID)
	if err != nil {
		return nil, err
	}
	files, err := q.files(ctx, p)
	if err != nil {
		return nil, err
	}
	s := &taskState{project: p, models: variantModels(files, t.Variant, q.projects), allowed: map[string]bool{},
		left: map[int]int{}}
	if len(t.Kinds) > 0 {
		for i := range s.models {
			if s.models[i].mix = projects.MetaOf(s.models[i].file.ProjectFile).Mix; s.models[i].mix == nil && s.models[i].problem == "" {
				s.models[i].problem = "the project does not hold the kinds of this task any more"
			}
		}
	}
	if t.Pieces > 0 && t.AutoCopies > 0 && t.Status != store.TaskDone {
		for i := range s.models {
			s.models[i].layOut(q.projects.Layout(p, s.models[i].file.ProjectFile, s.models[i].model), t.AutoCopies)
		}
	}
	for i := range s.models {
		s.models[i].partPlates(t)
	}
	targets, err := q.projects.Targets(ctx, p, nil)
	if err != nil {
		return nil, err
	}
	for _, tg := range targets {
		if len(t.OnlyPrinters) == 0 || slices.Contains(t.OnlyPrinters, tg.PrinterID) {
			s.allowed[tg.PrinterID] = true
		}
	}
	v := &TaskView{Task: t, Plates: []PlateView{}, ProjectCode: p.Code, ProjectName: p.Name, ProjectOrder: p.OrderRef, Models: []string{},
		Filaments: []projects.Filament{}, Printers: []Candidate{}, Prints: []TaskPrint{}, Issues: []TaskIssue{}}
	v.Name = TaskName(t, p)
	if v.Started, err = q.started(ctx, t, printing); err != nil {
		return nil, err
	}
	all := make([]store.ProjectFile, len(files))
	for i, f := range files {
		all[i] = f.ProjectFile
	}
	if v.Cover = projects.CoverOf(*p, all, t.Variant); v.Cover != 0 {
		for _, f := range all {
			if f.ID == v.Cover {
				v.CoverTime = f.ModTime.Format(time.RFC3339)
			}
		}
	}
	for _, mf := range s.models {
		if mf.problem == "" {
			v.Models = append(v.Models, mf.model)
		}
	}
	if len(s.models) > 0 {
		meta := metaOf(s.models[0].file)
		v.Filaments = append(v.Filaments, meta.Filaments...)
		for _, mf := range s.models {
			if sl := mf.file.Slice; sl != nil && (len(sl.Findings) > 0 || sl.Fixing) {
				v.File, v.Slice = mf.file.ID, sl
				break
			}
		}
	} else {
		v.Problem = "the variant has no slicer project for a printer any more"
	}
	if printsNowhere(s.models, q.projects.FarmModels()) {
		v.Problem = "Cannot be printed on any printer of the farm"
	}
	for i, k := range t.Kinds {
		kv := KindView{TaskKind: k, Printing: printing[-1-i]}
		kv.Left = piecesLeft(k.Pieces, k.Done, kv.Printing, k.Spare)
		s.kinds, v.Kinds = append(s.kinds, kv.Left), append(v.Kinds, kv)
	}
	for _, tp := range t.Plates {
		pv := PlateView{TaskPlate: tp, Printing: printing[tp.Plate], Models: []string{}}
		pv.Left = piecesLeft(tp.Copies, tp.Done, pv.Printing, t.Spare)
		for _, mf := range s.models {
			if mf.problem != "" {
				continue
			}
			for _, pl := range mf.plates {
				if pl.Index != tp.Plate {
					continue
				}
				pv.Models = append(pv.Models, mf.model)
				if t.Pieces > 0 {
					n := piecesOf(mf, tp)
					if mf.mix != nil {
						n *= mf.mix.SetSize()
					}
					if pv.PerModel == nil {
						pv.Per, pv.PerModel = n, map[string]int{}
					}
					pv.PerModel[mf.model] = n
				}
				if pv.Name == "" {
					pv.Name = pl.Name
				}
				if pv.Pieces == 0 {
					pv.Pieces, pv.TimeS, pv.WeightG = pl.Pieces, pl.TimeS, pl.WeightG
				}
				if len(pv.Grams) == 0 {
					pv.Grams = pl.Grams // of the first model sliced
				}
			}
		}
		s.left[tp.Plate] = pv.Left
		if len(s.kinds) > 0 {
			pv.Left = 0
			for _, n := range s.kinds {
				pv.Left += n
			}
			s.left[tp.Plate] = s.setsLeft()
		}
		v.Plates = append(v.Plates, pv)
	}
	s.view = v
	return s, nil
}

// candidates lists the printers a task may go to; checkPlates checks its
// plates on the free ones.
func (q *Queue) candidates(s *taskState, printers []printer.Status, held map[string]int64) []Candidate {
	out := []Candidate{}
	for _, st := range printers {
		if !s.allowed[st.ID] {
			continue
		}
		model := groups.ModelOf(st)
		mf, ok := fileFor(s.models, model)
		if !ok {
			continue
		}
		c := Candidate{PrinterID: st.ID, Label: st.Label, Name: st.Name, Model: model, State: string(st.State),
			Reason: freeReason(st), Plates: []PlateCheck{}, Switched: mf.switched}
		if mf.switched {
			c.From = projects.PrinterModel(mf.file.ProjectFile)
		}
		if !st.Online {
			c.State = "offline"
		}
		if mf.problem != "" {
			c.Reason, c.CannotPrint = mf.problem, true
		}
		if c.Reason == "" && q.sentTo(st.ID) {
			c.Reason = "a print was just sent to it"
		}
		if held[st.ID] != 0 {
			c.Held = true
			if c.Reason == "" {
				c.Reason = "given to the operator for service"
			}
		}
		c.Free = c.Reason == ""
		out = append(out, c)
	}
	return out
}

// checkPlates checks the plates still to start on the free printers of a task
// and puts the ready printers first.
func (q *Queue) checkPlates(s *taskState) {
	out := s.view.Printers
	for i := range out {
		c := &out[i]
		mf, ok := fileFor(s.models, c.Model)
		if ok && c.Free && s.view.Status == store.TaskActive {
			loud := false
			for _, pl := range mf.plates {
				if s.left[pl.Index] <= 0 {
					continue
				}
				tp := taskPlate(s.view.Task, pl.Index)
				copies := mf.copiesFor(tp, s.left[pl.Index])
				if n, ok := s.sizes[c.PrinterID][pl.Index]; ok {
					if n == 0 {
						loud = true
						continue
					}
					copies = min(copies, n)
				}
				opt := launch.Options{Colors: s.view.Colors, Fixed: s.view.ColorSet, Copies: copies}
				if mf.mix != nil {
					opt.Copies, opt.Counts = 0, mixCounts(mf.mix, s.kinds, copies)
				}
				partOptions(&opt, tp)
				r, err := q.sender.Check(mf.file.ProjectFile, c.PrinterID, tp.Real(), opt)
				if err != nil {
					continue
				}
				if mf.mix != nil {
					share := mixShare(mf.mix, opt.Counts, copies)
					r.TimeS, r.WeightG = int(float64(mf.layout.Time(copies))*share), mf.layout.Weight(copies)*share
				} else if mf.copies > 1 { // the layout knows better than n times one copy
					r.TimeS, r.WeightG = mf.layout.Time(copies), mf.layout.Weight(copies)
				}
				pc := PlateCheck{Plate: pl.Index, Check: r, Copies: copies}
				if s.view.Pieces > 0 {
					pc.Pieces = piecesOfOne(mf, tp) * max(1, copies)
				}
				if mf.mix != nil {
					pc.Pieces, pc.Counts = sum(opt.Counts), opt.Counts
				} else if mf.copies > 1 {
					pc.MaxCopies = mf.copies
					if s.view.Quiet { // a larger one may run into the quiet hours
						pc.MaxCopies = copies
					}
					for n := 1; n <= pc.MaxCopies; n++ {
						pc.CopyTimes = append(pc.CopyTimes, mf.layout.Time(n))
					}
				}
				c.Plates = append(c.Plates, pc)
				c.Ready = c.Ready || r.OK
			}
			if loud && len(c.Plates) == 0 {
				c.Free, c.Reason = false, "a print started now would run into the quiet hours"
			}
		}
	}
	rank := func(c Candidate) int {
		switch {
		case c.Ready:
			return 0
		case c.Free:
			return 1
		case c.State != "offline":
			return 2
		}
		return 3
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
}

// Start sends a plate of a task to a printer and starts it, without a
// confirmation. slots are the slots a person chose for the filaments (colour
// rule "manual").
func (q *Queue) Start(ctx context.Context, printerID string, taskID int64, plate, copies int, more, timelapse bool,
	slots map[int]printer.TrayRef) (launch.Result, error) {
	pr, r, err := q.Prepare(ctx, printerID, taskID, plate, copies, more, timelapse, slots)
	if err != nil {
		return r, err
	}
	return q.Confirm(ctx, pr.ID)
}

// Prepare slices a plate of a task for a printer and draws it: the print waits
// for a person to confirm it (Confirm) or not (Cancel). Meanwhile the copy
// stays reserved for that printer. copies limits what the farm lays out on
// the plate (PlateCheck.Copies; 0 = a full plate or what is missing); with
// more it may be over what is missing, to use a spool up.
func (q *Queue) Prepare(ctx context.Context, printerID string, taskID int64, plate, copies int, more, timelapse bool,
	slots map[int]printer.TrayRef) (*launch.Prepared, launch.Result, error) {
	q.startMu.Lock()
	reserved := false
	defer func() {
		if !reserved {
			q.startMu.Unlock()
		}
	}()
	t, err := q.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, launch.Result{}, err
	}
	if t.Status != store.TaskActive {
		return nil, launch.Result{}, ErrNotActive
	}
	st, ok := q.hub.Get(printerID)
	if !ok {
		return nil, launch.Result{}, fmt.Errorf("printer %s not found", printerID)
	}
	printing, err := q.printing(ctx)
	if err != nil {
		return nil, launch.Result{}, err
	}
	s, err := q.taskState(ctx, *t, printing[t.ID])
	if err != nil {
		return nil, launch.Result{}, err
	}
	if !s.allowed[printerID] {
		return nil, launch.Result{}, ErrNotAllowed
	}
	mf, ok := fileFor(s.models, groups.ModelOf(st))
	if !ok {
		return nil, launch.Result{}, ErrNoFiles
	}
	if mf.problem != "" {
		return nil, launch.Result{}, fmt.Errorf("%w: %s", ErrCannotSwitch, mf.problem)
	}
	f := mf.file
	left, known := s.left[plate]
	if !known {
		return nil, launch.Result{}, ErrNoPlate
	}
	if left <= 0 {
		return nil, launch.Result{}, ErrNothing
	}
	if q.sentTo(printerID) {
		return nil, launch.Result{}, ErrPrinterTaken
	}
	if q.held(ctx)[printerID] != 0 {
		return nil, launch.Result{}, launch.ErrHeld
	}
	opt := launch.Options{Timelapse: timelapse, Colors: t.Colors, Slots: slots, TaskID: taskID, Fixed: t.ColorSet,
		Copies: mf.copiesFor(taskPlate(*t, plate), left)}
	opt.Copies = askedCopies(opt.Copies, copies, more, mf)
	if t.Pieces > 0 {
		opt.Pieces = piecesOfOne(mf, taskPlate(*t, plate)) * max(1, opt.Copies)
	}
	if mf.mix != nil {
		opt.Counts = mixCounts(mf.mix, s.kinds, opt.Copies)
		opt.Copies, opt.Pieces = 0, sum(opt.Counts)
	}
	tp := taskPlate(*t, plate)
	partOptions(&opt, tp)
	// Under the rules "same" and "one" the colours of this print are fixed for
	// the task now, before the long send: a plate started on another printer
	// meanwhile must take them too. They are let go again when the send fails.
	var fixedNow []int
	if t.Colors == store.ColorsSame || t.Colors == store.ColorsOne {
		if opt.Fixed, fixedNow, err = q.fixColors(ctx, t, f.ProjectFile, printerID, tp.Real(), opt); err != nil {
			return nil, launch.Result{}, err
		}
	}
	wasStarted := taskStarted(*t, printing[t.ID])
	// Reserve the copy before the long send, so no one else gets it.
	mine := pending{printerID: printerID, task: taskID, plate: plate, pieces: opt.Pieces, counts: opt.Counts, at: time.Now()}
	q.mu.Lock()
	q.pending = append(q.pending, mine)
	q.mu.Unlock()
	reserved = true
	q.startMu.Unlock()

	// Taken back when the print is not sent (failed, discarded, not confirmed).
	undo := func() {
		if len(fixedNow) > 0 {
			if e := q.store.UnfixTaskColors(context.Background(), taskID, fixedNow); e != nil {
				q.log.Warn("task colours", "task", taskID, "err", e)
			}
		}
		q.mu.Lock()
		for i, p := range q.pending {
			if p.printerID == mine.printerID && p.task == mine.task && p.plate == mine.plate && p.at.Equal(mine.at) {
				q.pending = append(q.pending[:i], q.pending[i+1:]...)
				break
			}
		}
		q.mu.Unlock()
	}

	q.log.Info("queue prepare", "task", taskID, "plate", plate, "printer", printerID, "file", f.Path)
	var id string
	pr, r, err := q.sender.Prepare(ctx, s.project, f.ProjectFile, printerID, tp.Real(), opt, func() {
		undo()
		q.mu.Lock()
		delete(q.waiting, id)
		q.mu.Unlock()
	})
	if err != nil {
		undo()
		return nil, r, err
	}
	id = pr.ID
	q.mu.Lock()
	for i, p := range q.pending {
		if p.printerID == mine.printerID && p.task == mine.task && p.plate == mine.plate && p.at.Equal(mine.at) {
			q.pending[i].waiting = pr.ID
		}
	}
	q.waiting[pr.ID] = waitingPrint{task: taskID, wasStarted: wasStarted, undo: undo, mine: mine}
	q.mu.Unlock()
	// The page may be old, and only now the length of the print is known.
	if t.Quiet {
		cal, now := q.Hours(ctx).calendar(true), time.Now()
		if cal.quietAt(now).Before(now.Add(time.Duration(r.TimeS) * time.Second)) {
			q.sender.Discard(pr.ID)
			return nil, launch.Result{}, ErrQuiet
		}
	}
	return pr, r, nil
}

// askedCopies is how many copies a print gets: want (a full plate, or what is
// missing), or what a person asked for (0 = nothing said). Only with more it
// goes over want, up to a full plate of a product the farm lays out.
func askedCopies(want, asked int, more bool, mf modelFile) int {
	switch {
	case asked <= 0:
		return want
	case more && mf.mix == nil && mf.copies > 1:
		return min(asked, mf.copies)
	}
	return min(want, asked)
}

// waitingPrint is a prepared print of the queue waiting for confirmation.
type waitingPrint struct {
	task       int64
	wasStarted bool
	undo       func()
	mine       pending
}

// Confirm sends a prepared print to its printer and starts it.
func (q *Queue) Confirm(ctx context.Context, id string) (launch.Result, error) {
	q.mu.Lock()
	w, ok := q.waiting[id]
	delete(q.waiting, id)
	if ok { // counts as sent from now: the printer has pendingFor to start it
		for i, p := range q.pending {
			if p.waiting == id {
				q.pending[i].waiting, q.pending[i].at = "", time.Now()
				w.mine = q.pending[i]
			}
		}
	}
	q.mu.Unlock()
	if !ok {
		return launch.Result{}, launch.ErrNoPrepared
	}
	q.log.Info("queue start", "task", w.task, "prepared", id)
	r, err := q.sender.Commit(ctx, id)
	if err != nil && !errors.Is(err, printer.ErrNoAck) {
		w.undo()
		q.mu.Lock()
		for i, p := range q.pending {
			if p.printerID == w.mine.printerID && p.task == w.mine.task && p.plate == w.mine.plate && p.at.Equal(w.mine.at) {
				q.pending = append(q.pending[:i], q.pending[i+1:]...)
				break
			}
		}
		q.mu.Unlock()
	}
	if (err == nil || errors.Is(err, printer.ErrNoAck)) && !w.wasStarted {
		q.raiseStarted(ctx, w.task)
	}
	return r, err
}

// Cancel drops a prepared print: nothing is sent, the copy is free again.
func (q *Queue) Cancel(id string) bool { return q.sender.Discard(id) }

// fixColors fixes for a task under the rule "same" or "one" the colours a print would
// use for filaments that have none yet. It returns the fixed colours and the
// filaments fixed by this print. A check that fails fixes nothing (the send
// fails the same way).
func (q *Queue) fixColors(ctx context.Context, t *store.Task, f store.ProjectFile, printerID string, plate int,
	opt launch.Options) (map[int]store.TaskColor, []int, error) {
	r, err := q.sender.Check(f, printerID, plate, opt)
	if err != nil || !r.OK {
		return t.ColorSet, nil, nil
	}
	add := map[int]store.TaskColor{}
	for _, fm := range r.Filaments {
		if _, ok := t.ColorSet[fm.Slot]; ok || fm.Tray == nil || fm.Match == "none" || fm.TrayColor == "" {
			continue
		}
		add[fm.Slot] = store.TaskColor{Type: fm.TrayType, Color: fm.TrayColor}
	}
	if len(add) == 0 {
		return t.ColorSet, nil, nil
	}
	set, err := q.store.FixTaskColors(ctx, t.ID, add)
	if err != nil {
		return nil, nil, err
	}
	var now []int
	for n := range add {
		now = append(now, n)
	}
	sort.Ints(now)
	q.log.Info("task colours fixed", "task", t.ID, "printer", printerID, "plate", plate, "colors", add)
	return set, now, nil
}

// started tells whether a plate of the task was ever started: a print of it
// recorded (any outcome), being sent or printing, a plate counted done, or
// colours fixed by a start.
// printing is the task's plates being sent or printing (from q.printing).
func (q *Queue) started(ctx context.Context, t store.Task, printing map[int]int) (bool, error) {
	if len(t.ColorSet) > 0 {
		return true, nil
	}
	if taskStarted(t, printing) {
		return true, nil
	}
	return q.store.TaskHasJob(ctx, t.ID)
}

// taskStarted tells whether a task has a plate printed or printing.
func taskStarted(t store.Task, printing map[int]int) bool {
	for _, n := range printing {
		if n > 0 {
			return true
		}
	}
	for _, p := range t.Plates {
		if p.Done > 0 {
			return true
		}
	}
	return false
}

// raiseStarted moves a task that has just been started for the first time up
// the queue, right after the tasks already started: starting it is choosing
// it before the ones still waiting.
func (q *Queue) raiseStarted(ctx context.Context, taskID int64) {
	list, err := q.store.ListTasks(ctx, 0)
	if err != nil {
		return
	}
	printing, err := q.printing(ctx)
	if err != nil {
		return
	}
	order, pos := startedOrder(list, printing, taskID)
	if err := q.store.OrderTasks(ctx, order); err != nil {
		q.log.Warn("queue order", "task", taskID, "err", err)
		return
	}
	q.log.Info("queue: started task moved up", "task", taskID, "position", pos)
}

// startedOrder is the open tasks in the order the queue takes them once task
// id is started: the started ones as they were, then id, then the rest as they
// were. pos is id's new position (1-based).
func startedOrder(list []store.Task, printing map[int64]map[int]int, id int64) ([]int64, int) {
	var started, waiting []int64
	for _, t := range list {
		switch {
		case t.Status == store.TaskDone || t.ID == id:
		case taskStarted(t, printing[t.ID]):
			started = append(started, t.ID)
		default:
			waiting = append(waiting, t.ID)
		}
	}
	return append(append(started, id), waiting...), len(started) + 1
}

// Picture is the picture of a prepared print (nil when it no longer waits).
func (q *Queue) Picture(id string) []byte { return q.sender.Picture(id) }
