package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Colour rules of a task.
const (
	ColorsFile   = "file"   // exactly the colours set in the slicer project
	ColorsManual = "manual" // a person picks the slots at start (same material, any colour)
	// ColorsSame: like ColorsManual at the first print of each filament; the
	// colour it was printed in is then fixed for every other plate of the task
	// (see Task.ColorSet), so all plates come out in the same colours.
	ColorsSame = "same"
	// ColorsOne: the whole print from one spool of the material, any colour
	// (a design in several colours printed in one). The colour of the first
	// print is then fixed for every other plate of the task (Task.ColorSet).
	ColorsOne = "one"
)

// TaskColor is the material and colour a filament of a task is printed in
// under ColorsSame, fixed by the first print that used the filament.
type TaskColor struct {
	Type  string `json:"type"`
	Color string `json:"color"` // #RRGGBB, #RRGGBB80 when see-through
}

// Task states.
const (
	TaskActive = "active"
	TaskPaused = "paused"
	TaskDone   = "done"
)

// Task is one entry of the print queue: a variant of a product, every plate of
// it printed Copies times.
type Task struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	Variant   string `json:"variant"`
	Name      string `json:"name"`
	Sets      int    `json:"sets"` // how many times the whole variant was asked for
	Colors    string `json:"colors"`
	// ColorSet are the fixed colours under ColorsSame and ColorsOne, by filament number of
	// the project (1-based).
	ColorSet map[int]TaskColor `json:"color_set,omitempty"`
	Status   string            `json:"status"`
	Position int               `json:"position"`
	Notes    string            `json:"notes"`
	// Night: the queue proposes the long plates in the night window (queue
	// setting) and the short ones in the day.
	Night bool `json:"night"`
	// Pieces makes the task a serial one: this many good pieces are asked
	// for. Copies and Done of its plates then count pieces, not prints, and
	// each print adds the good pieces it gave (0 = an ordinary task).
	Pieces int `json:"pieces,omitempty"`
	// SeriesID is the series the task is a row of (0 = none); Series its name.
	SeriesID int64  `json:"series_id,omitempty"`
	Series   string `json:"series,omitempty"`
	// OnlyPrinters are the printers (ids) the task may go to; empty = every
	// printer the product may go to.
	OnlyPrinters []string `json:"only_printers,omitempty"`
	// DueAt is when a serial task should be ready (zero = no due time); Quiet
	// keeps its prints out of the quiet hours of the farm (queue package).
	DueAt time.Time `json:"due_at,omitzero"`
	Quiet bool      `json:"quiet,omitempty"`
	// AutoCopies lets the farm lay out a serial task: at most this many copies
	// of the project on a plate, fewer on a printer where fewer fit (0 = the
	// project's own layout).
	AutoCopies int `json:"auto_copies,omitempty"`
	// Spare is how many percent of the pieces are expected to come out bad:
	// a serial task prints that many more at once.
	Spare int `json:"spare,omitempty"`
	// Kinds are the kinds of product a serial task prints together on its
	// plate (a project of the farm's own making holds one of each); empty for
	// every other task. Copies and Done of the plate are then their sums.
	Kinds []TaskKind `json:"kinds,omitempty"`

	CreatedAt time.Time   `json:"created_at"`
	DoneAt    time.Time   `json:"done_at,omitzero"`
	Plates    []TaskPlate `json:"plates"`
}

// TaskPlate is how often one plate of a task is needed and how often it came
// out well.
type TaskPlate struct {
	Plate  int `json:"plate"`
	Copies int `json:"copies"`
	Done   int `json:"done"`
	// ManualDone is how much of Done a person set by hand (see
	// TaskPlateEdit), not counted from prints; negative when taken off.
	ManualDone int `json:"manual_done,omitempty"`
	// PerPlate is how many pieces one print of the plate gives, by the
	// printer model of the slicer project (serial tasks; a model not named
	// counts the objects on the plate).
	PerPlate map[string]int `json:"per_plate,omitempty"`
	// Of is set on a plate that prints only some things (Parts) of another
	// plate of the task again: that plate's number in the slicer project.
	// Share is their part of its material.
	Of    int       `json:"of,omitempty"`
	Parts []PartRef `json:"parts,omitempty"`
	Share float64   `json:"-"`
}

// Real is the number of the plate in the slicer project.
func (p TaskPlate) Real() int {
	if p.Of > 0 {
		return p.Of
	}
	return p.Plate
}

func perPlateText(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func parsePerPlate(s string) map[string]int {
	var m map[string]int
	if s != "" {
		_ = json.Unmarshal([]byte(s), &m)
	}
	return m
}

// TaskPlateEdit is one change a person made by hand to the counts of a task
// plate.
type TaskPlateEdit struct {
	ID         int64     `json:"id"`
	TaskID     int64     `json:"task_id"`
	Plate      int       `json:"plate"`
	At         time.Time `json:"at"`
	CopiesFrom int       `json:"copies_from"`
	CopiesTo   int       `json:"copies_to"`
	DoneFrom   int       `json:"done_from"`
	DoneTo     int       `json:"done_to"`
	Reason     string    `json:"reason"`
}

// plateCols reads a task plate with the part of its done count set by hand.
const plateCols = `tp.task_id, tp.plate, tp.copies, tp.done,
	(SELECT COALESCE(SUM(e.done_to - e.done_from), 0) FROM task_plate_edits e WHERE e.task_id = tp.task_id AND e.plate = tp.plate), tp.per_plate,
	tp.of_plate, tp.parts, tp.share`

// Errors for unknown tasks and plates.
var (
	ErrTaskNotFound  = errors.New("task not found")
	ErrTaskPlateGone = errors.New("the task has no such plate")
)

// CreateTask adds a task at the end of the queue.
func (s *Store) CreateTask(ctx context.Context, t *Task) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertTask(ctx, tx, t); err != nil {
		return err
	}
	return tx.Commit()
}

func insertTask(ctx context.Context, tx *sql.Tx, t *Task) error {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	if t.Status == "" {
		t.Status = TaskActive
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) + 1 FROM tasks`).Scan(&t.Position); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO tasks (project_id, variant, name, sets, colors, status, position, notes, night, pieces, series_id, only_printers,
		auto_copies, spare, due_at, quiet, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ProjectID, t.Variant, t.Name, t.Sets, t.Colors, t.Status, t.Position, t.Notes, t.Night, t.Pieces,
		t.SeriesID, printersText(t.OnlyPrinters), t.AutoCopies, t.Spare, dueText(t.DueAt), t.Quiet, ts(t.CreatedAt))
	if err != nil {
		return err
	}
	if t.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for _, p := range t.Plates {
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_plates (task_id, plate, copies, done, per_plate) VALUES (?, ?, ?, ?, ?)`,
			t.ID, p.Plate, p.Copies, p.Done, perPlateText(p.PerPlate)); err != nil {
			return err
		}
	}
	for i, k := range t.Kinds {
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_kinds (task_id, kind, name, project_id, variant, pieces, spare) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			t.ID, i+1, k.Name, k.ProjectID, k.Variant, k.Pieces, k.Spare); err != nil {
			return err
		}
	}
	return nil
}

func printersText(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

func dueText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

// SetTaskRules sets the due time (zero = none) and the quiet mark of a serial task.
func (s *Store) SetTaskRules(ctx context.Context, id int64, due time.Time, quiet bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET due_at = ?, quiet = ? WHERE id = ?`, dueText(due), quiet, id)
	return err
}

// RunningPrint is a print of a queue task not ended yet.
type RunningPrint struct {
	TaskID        int64
	PrinterID     string
	Plate, Pieces int
}

// RunningPrints lists the prints of queue tasks on the printers now.
func (s *Store) RunningPrints(ctx context.Context) ([]RunningPrint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, printer_id, task_plate, MAX(1, pieces) FROM print_jobs WHERE task_id > 0 AND ended_at = ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunningPrint
	for rows.Next() {
		var r RunningPrint
		if err := rows.Scan(&r.TaskID, &r.PrinterID, &r.Plate, &r.Pieces); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const taskCols = `id, project_id, variant, name, sets, colors, status, position, notes, created_at, done_at, color_set, night, pieces,
	series_id, COALESCE((SELECT s.name FROM series s WHERE s.id = series_id), ''), only_printers, auto_copies, spare, due_at, quiet`

func scanTask(r scanner) (Task, error) {
	var t Task
	var created, done, set, only, due string
	err := r.Scan(&t.ID, &t.ProjectID, &t.Variant, &t.Name, &t.Sets, &t.Colors, &t.Status, &t.Position, &t.Notes, &created, &done, &set, &t.Night, &t.Pieces,
		&t.SeriesID, &t.Series, &only, &t.AutoCopies, &t.Spare, &due, &t.Quiet)
	t.CreatedAt, t.DoneAt, t.DueAt = parseTS(created), parseTS(done), parseTS(due)
	if set != "" {
		_ = json.Unmarshal([]byte(set), &t.ColorSet)
	}
	if only != "" {
		_ = json.Unmarshal([]byte(only), &t.OnlyPrinters)
	}
	t.Plates = []TaskPlate{}
	return t, err
}

// ListTasks returns the open tasks in queue order, then the finished ones,
// newest first (at most doneLimit of them).
func (s *Store) ListTasks(ctx context.Context, doneLimit int) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM (
		SELECT * FROM (SELECT * FROM tasks WHERE status != 'done' ORDER BY position, id)
		UNION ALL
		SELECT * FROM (SELECT * FROM tasks WHERE status = 'done' ORDER BY done_at DESC, id DESC LIMIT ?))`, doneLimit)
	if err != nil {
		return nil, err
	}
	var out []Task
	index := map[int64]int{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[t.ID] = len(out)
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	prow, err := s.db.QueryContext(ctx, `SELECT `+plateCols+` FROM task_plates tp ORDER BY tp.task_id, tp.plate`)
	if err != nil {
		return nil, err
	}
	defer prow.Close()
	for prow.Next() {
		var id int64
		var p TaskPlate
		var per, parts string
		if err := prow.Scan(&id, &p.Plate, &p.Copies, &p.Done, &p.ManualDone, &per, &p.Of, &parts, &p.Share); err != nil {
			return nil, err
		}
		p.PerPlate, p.Parts = parsePerPlate(per), parseParts(parts)
		if i, ok := index[id]; ok {
			out[i].Plates = append(out[i].Plates, p)
		}
	}
	if err := prow.Err(); err != nil {
		return nil, err
	}
	prow.Close()
	kinds, err := s.taskKinds(ctx, 0)
	for id, k := range kinds {
		if i, ok := index[id]; ok {
			out[i].Kinds = k
		}
	}
	return out, err
}

// GetTask returns one task with its plates.
func (s *Store) GetTask(ctx context.Context, id int64) (*Task, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+plateCols+` FROM task_plates tp WHERE tp.task_id = ? ORDER BY tp.plate`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p TaskPlate
		var task int64
		var per, parts string
		if err := rows.Scan(&task, &p.Plate, &p.Copies, &p.Done, &p.ManualDone, &per, &p.Of, &parts, &p.Share); err != nil {
			return nil, err
		}
		p.PerPlate, p.Parts = parsePerPlate(per), parseParts(parts)
		t.Plates = append(t.Plates, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	kinds, err := s.taskKinds(ctx, id)
	t.Kinds = kinds[id]
	return &t, err
}

// UpdateTask saves the name, notes, colour rule, night flag and state (active
// or paused; done is set by the plates).
func (s *Store) UpdateTask(ctx context.Context, t *Task) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET name = ?, notes = ?, colors = ?, status = ?, night = ? WHERE id = ?`,
		t.Name, t.Notes, t.Colors, t.Status, t.Night, t.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	return s.settleTask(ctx, t.ID)
}

// FixTaskColors fixes the colours of the filaments of a task that have none
// yet (a filament already fixed keeps its colour) and returns the set.
func (s *Store) FixTaskColors(ctx context.Context, id int64, add map[int]TaskColor) (map[int]TaskColor, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT color_set FROM tasks WHERE id = ?`, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}
	set := map[int]TaskColor{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &set)
	}
	changed := false
	for n, c := range add {
		if _, ok := set[n]; !ok && n > 0 && c.Color != "" {
			set[n] = c
			changed = true
		}
	}
	if !changed {
		return set, nil
	}
	b, _ := json.Marshal(set)
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET color_set = ? WHERE id = ?`, string(b), id); err != nil {
		return nil, err
	}
	return set, tx.Commit()
}

// UnfixTaskColors lets go of the colours of some filaments of a task (a print
// that fixed them was not sent).
func (s *Store) UnfixTaskColors(ctx context.Context, id int64, filaments []int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT color_set FROM tasks WHERE id = ?`, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskNotFound
		}
		return err
	}
	set := map[int]TaskColor{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &set)
	}
	for _, n := range filaments {
		delete(set, n)
	}
	out := ""
	if len(set) > 0 {
		b, _ := json.Marshal(set)
		out = string(b)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET color_set = ? WHERE id = ?`, out, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearTaskColors forgets the fixed colours of a task: the next print fixes them again.
func (s *Store) ClearTaskColors(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET color_set = '' WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	return nil
}

// DeleteTask removes a task (its jobs keep their history).
func (s *Store) DeleteTask(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	return nil
}

// OrderTasks puts the given tasks first, in this order.
func (s *Store) OrderTasks(ctx context.Context, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET position = ? WHERE id = ?`, i+1, id); err != nil {
			return err
		}
	}
	list, _ := json.Marshal(ids)
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET position = position + ? WHERE id NOT IN (SELECT value FROM json_each(?))`,
		len(ids), string(list)); err != nil {
		return err
	}
	return tx.Commit()
}

// SetTaskPlate sets by hand how often a plate is needed and how often it came
// out well, and records the change (see TaskPlateEdit). It returns the change,
// nil when the counts were already so.
func (s *Store) SetTaskPlate(ctx context.Context, taskID int64, p TaskPlate, reason string, at time.Time) (*TaskPlateEdit, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	e := &TaskPlateEdit{TaskID: taskID, Plate: p.Plate, At: at, CopiesTo: p.Copies, DoneTo: p.Done, Reason: reason}
	err = tx.QueryRowContext(ctx, `SELECT copies, done FROM task_plates WHERE task_id = ? AND plate = ?`, taskID, p.Plate).
		Scan(&e.CopiesFrom, &e.DoneFrom)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTaskPlateGone
	}
	if err != nil {
		return nil, err
	}
	if e.CopiesFrom == e.CopiesTo && e.DoneFrom == e.DoneTo {
		return nil, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_plates SET copies = ?, done = ? WHERE task_id = ? AND plate = ?`,
		p.Copies, p.Done, taskID, p.Plate); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO task_plate_edits (task_id, plate, at, copies_from, copies_to, done_from, done_to, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, taskID, p.Plate, ts(at), e.CopiesFrom, e.CopiesTo, e.DoneFrom, e.DoneTo, reason)
	if err != nil {
		return nil, err
	}
	if e.ID, err = res.LastInsertId(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return e, s.settleTask(ctx, taskID)
}

// TaskPlateEdits returns the changes made by hand to the plates of a task,
// oldest first.
func (s *Store) TaskPlateEdits(ctx context.Context, taskID int64) ([]TaskPlateEdit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, plate, at, copies_from, copies_to, done_from, done_to, reason
		FROM task_plate_edits WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskPlateEdit{}
	for rows.Next() {
		var e TaskPlateEdit
		var at string
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Plate, &at, &e.CopiesFrom, &e.CopiesTo, &e.DoneFrom, &e.DoneTo, &e.Reason); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// JobRejected is the result shown for a finished print a person found bad.
const JobRejected = "rejected"

// RejectJob records that a person found a finished print bad. A queue print
// is taken back: its plate counts one print less, so the task is open again
// and the plate offered once more. Rejecting twice changes nothing.
func (s *Store) RejectJob(ctx context.Context, id int64, reason string, at time.Time) error {
	return s.MarkJobBad(ctx, id, reason, at, true)
}

// ErrNotRejected is returned when undoing a reject of a print not found bad.
var ErrNotRejected = errors.New("this print is not marked bad")

// MarkJobBad records that a finished print was found bad, also long after
// it ended. reprint: a queue print is taken back from its plate, so the task
// is open again and the plate printed once more; otherwise it only counts as
// bad. Marking twice changes nothing.
func (s *Store) MarkJobBad(ctx context.Context, id int64, reason string, at time.Time, reprint bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var result, rejected string
	var task int64
	var plate, counted int
	if err := tx.QueryRowContext(ctx, `SELECT result, rejected_at, task_id, task_plate, `+jobCounted+` FROM print_jobs WHERE id = ?`, id).
		Scan(&result, &rejected, &task, &plate, &counted); err != nil {
		return err
	}
	if result != "finished" {
		return fmt.Errorf("only a finished print can be rejected (this one: %s)", result)
	}
	if rejected != "" {
		return nil
	}
	if task == 0 {
		reprint = false
	}
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET rejected_at = ?, reject_reason = ?, reject_reprint = ? WHERE id = ?`,
		ts(at), reason, reprint, id); err != nil {
		return err
	}
	if reprint {
		// The whole plate is printed again: its bad things need no print of their own.
		parts, err := badParts(ctx, tx, `job_id = ?`, id)
		if err != nil {
			return err
		}
		if _, err := dropBadParts(ctx, tx, parts); err != nil {
			return err
		}
		if err := addJob(ctx, tx, id, task, plate, -counted); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if task > 0 {
		return s.settleTask(ctx, task)
	}
	return nil
}

// UnrejectJob takes back a "found bad" mark made by mistake: the print counts
// as good again, and a plate it was taken back from gets it back.
func (s *Store) UnrejectJob(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rejected string
	var task int64
	var plate, counted int
	var reprint bool
	if err := tx.QueryRowContext(ctx, `SELECT rejected_at, task_id, task_plate, reject_reprint, `+jobCounted+` FROM print_jobs WHERE id = ?`, id).
		Scan(&rejected, &task, &plate, &reprint, &counted); err != nil {
		return err
	}
	if rejected == "" {
		return ErrNotRejected
	}
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET rejected_at = '', reject_reason = '', reject_reprint = 0 WHERE id = ?`, id); err != nil {
		return err
	}
	if reprint && task > 0 {
		if err := addJob(ctx, tx, id, task, plate, counted); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if reprint && task > 0 {
		return s.settleTask(ctx, task)
	}
	return nil
}

// PlatePrint is a finished print of a task plate, for finding which one a
// bad copy came from.
type PlatePrint struct {
	JobID        int64     `json:"job_id"`
	PrinterID    string    `json:"printer_id"`
	Label        string    `json:"label"`
	PrinterName  string    `json:"printer_name"`
	Model        string    `json:"model"`
	Name         string    `json:"name"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at"`
	RejectedAt   time.Time `json:"rejected_at,omitzero"`
	RejectReason string    `json:"reject_reason,omitempty"`
	Reprint      bool      `json:"reprint,omitempty"`   // the reject took the print back from the plate
	PhotoID      int64     `json:"photo_id,omitempty"`  // photo at the last layer or the end
	SlicedID     int64     `json:"sliced_id,omitempty"` // picture of what was sliced
	// Pieces are the pieces on the plate of a serial print and Good how many
	// of them came out good (0, 0 for an ordinary print).
	Pieces int `json:"pieces,omitempty"`
	Good   int `json:"good,omitempty"`
	// Kinds are the pieces of every kind of a mixed task.
	Kinds []JobKind `json:"kinds,omitempty"`
	// BadParts are the things of the print found bad; the rest is good.
	BadParts []BadParts `json:"bad_parts,omitempty"`
}

// PlatePrints lists the finished prints of a task plate, newest first.
func (s *Store) PlatePrints(ctx context.Context, taskID int64, plate int) ([]PlatePrint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT j.id, j.printer_id, COALESCE(p.label, ''), COALESCE(p.name, ''), j.model, j.name,
		j.started_at, j.ended_at, j.rejected_at, j.reject_reason, j.reject_reprint,
		COALESCE((SELECT MAX(m.id) FROM media m WHERE m.job_id = j.id AND m.kind = 'photo'), 0),
		COALESCE((SELECT MAX(m.id) FROM media m WHERE m.job_id = j.id AND m.kind = 'sliced'), 0), j.pieces, j.good, j.kinds
		FROM print_jobs j LEFT JOIN printers p ON p.id = j.printer_id
		WHERE j.task_id = ? AND j.task_plate = ? AND j.result = 'finished' ORDER BY j.ended_at DESC, j.id DESC`, taskID, plate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatePrint{}
	for rows.Next() {
		var p PlatePrint
		var a, b, rej, kinds string
		if err := rows.Scan(&p.JobID, &p.PrinterID, &p.Label, &p.PrinterName, &p.Model, &p.Name, &a, &b, &rej, &p.RejectReason,
			&p.Reprint, &p.PhotoID, &p.SlicedID, &p.Pieces, &p.Good, &kinds); err != nil {
			return nil, err
		}
		p.StartedAt, p.EndedAt, p.RejectedAt = parseTS(a), parseTS(b), parseTS(rej)
		p.Kinds = parseJobKinds(kinds)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	names, err := s.taskKinds(ctx, taskID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(out))
	for i := range out {
		ids[i] = out[i].JobID
		nameKinds(out[i].Kinds, names[taskID])
	}
	bad, err := s.JobBadParts(ctx, ids)
	for i := range out {
		out[i].BadParts = bad[out[i].JobID]
	}
	return out, err
}

// TaskPlatePrinted counts one good print of a plate.
func (s *Store) TaskPlatePrinted(ctx context.Context, taskID int64, plate int) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE task_plates SET done = done + 1 WHERE task_id = ? AND plate = ?`,
		taskID, plate); err != nil {
		return err
	}
	return s.settleTask(ctx, taskID)
}

// settleTask marks a task done when every plate has its copies, and open
// again when a plate is missing (copies raised, a print taken back).
func (s *Store) settleTask(ctx context.Context, id int64) error {
	var missing int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_plates WHERE task_id = ? AND done < copies`, id).Scan(&missing); err != nil {
		return err
	}
	if missing == 0 {
		_, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = 'done', done_at = ? WHERE id = ? AND status != 'done'`,
			ts(time.Now()), id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = 'active', done_at = '' WHERE id = ? AND status = 'done'`, id)
	return err
}

// TaskPrinting counts the prints of each task plate that are running now
// (serial tasks: the pieces on them): task id -> plate -> prints.
func (s *Store) TaskPrinting(ctx context.Context) (map[int64]map[int]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, task_plate, SUM(MAX(1, pieces)) FROM print_jobs
		WHERE task_id > 0 AND ended_at = '' GROUP BY task_id, task_plate`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[int]int{}
	for rows.Next() {
		var id int64
		var plate, n int
		if err := rows.Scan(&id, &plate, &n); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[int]int{}
		}
		out[id][plate] = n
	}
	return out, rows.Err()
}

// JobTask returns the task and plate a job was printed for (0 when none).
func (s *Store) JobTask(ctx context.Context, jobID int64) (int64, int, error) {
	var id int64
	var plate int
	err := s.db.QueryRowContext(ctx, `SELECT task_id, task_plate FROM print_jobs WHERE id = ?`, jobID).Scan(&id, &plate)
	return id, plate, err
}

// TaskJob is a print the queue sent for a task.
type TaskJob struct {
	JobID     int64     `json:"job_id"`
	PrinterID string    `json:"printer_id"`
	TaskID    int64     `json:"task_id"`
	Plate     int       `json:"plate"`
	PlateName string    `json:"plate_name,omitempty"` // the plate's name in the slicer
	Result    string    `json:"result,omitempty"`     // "" while printing, finished, failed, canceled, rejected
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	// Reason is why it stopped: what a person or the printer said.
	Reason string `json:"reason,omitempty"`
}

const taskJobCols = `id, printer_id, task_id, task_plate, plate_name, result, started_at, ended_at, stop_reason, printer_reason,
	rejected_at, reject_reason`

func (s *Store) taskJobs(ctx context.Context, where string, args ...any) ([]TaskJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskJobCols+` FROM print_jobs WHERE task_id > 0 AND `+where+
		` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskJob
	for rows.Next() {
		var j TaskJob
		var started, ended, stop, why, rejected, rejectWhy string
		if err := rows.Scan(&j.JobID, &j.PrinterID, &j.TaskID, &j.Plate, &j.PlateName, &j.Result, &started, &ended, &stop, &why,
			&rejected, &rejectWhy); err != nil {
			return nil, err
		}
		j.StartedAt, j.EndedAt = parseTS(started), parseTS(ended)
		j.Reason = stop
		if j.Reason == "" {
			j.Reason = why
		}
		if rejected != "" {
			// Shown as of when it was found bad, so it is not hidden by an
			// earlier "seen".
			j.Result, j.Reason, j.EndedAt = JobRejected, rejectWhy, parseTS(rejected)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// OpenTaskJobs returns the queue prints that have not ended.
func (s *Store) OpenTaskJobs(ctx context.Context) ([]TaskJob, error) {
	return s.taskJobs(ctx, `ended_at = ''`)
}

// TaskJobsByID returns the queue prints among the given jobs.
func (s *Store) TaskJobsByID(ctx context.Context, ids []int64) ([]TaskJob, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	q := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		q[i], args[i] = "?", id
	}
	return s.taskJobs(ctx, `id IN (`+strings.Join(q, ",")+`)`, args...)
}

// TaskIssues returns, per open task, the failed and stopped prints a person
// has not marked as seen yet.
func (s *Store) TaskIssues(ctx context.Context) (map[int64][]TaskJob, error) {
	seen := map[int64]time.Time{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, issues_seen_at FROM tasks WHERE status != 'done'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return nil, err
		}
		seen[id] = parseTS(at)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	jobs, err := s.taskJobs(ctx, `(result IN ('failed', 'canceled') OR rejected_at != '')`)
	if err != nil {
		return nil, err
	}
	out := map[int64][]TaskJob{}
	for _, j := range jobs {
		at, open := seen[j.TaskID]
		if open && j.EndedAt.After(at) {
			out[j.TaskID] = append(out[j.TaskID], j)
		}
	}
	return out, nil
}

// SetTaskIssuesSeen marks the failed prints of a task so far as seen.
func (s *Store) SetTaskIssuesSeen(ctx context.Context, id int64, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET issues_seen_at = ? WHERE id = ?`, ts(at), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskNotFound
	}
	return nil
}

// ProjectTaskActivity tells how many tasks of a project are still open and
// when its tasks were last added or finished (zero when it has none).
func (s *Store) ProjectTaskActivity(ctx context.Context, projectID int64) (int, time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT created_at, done_at FROM tasks WHERE project_id = ?`, projectID)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer rows.Close()
	open := 0
	var last time.Time
	for rows.Next() {
		var created, done string
		if err := rows.Scan(&created, &done); err != nil {
			return 0, time.Time{}, err
		}
		if done == "" {
			open++
		}
		for _, t := range []time.Time{parseTS(created), parseTS(done)} {
			if t.After(last) {
				last = t
			}
		}
	}
	return open, last, rows.Err()
}

// TaskHasJob tells whether any print of the task was ever started (whatever
// its outcome).
func (s *Store) TaskHasJob(ctx context.Context, taskID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM print_jobs WHERE task_id = ? LIMIT 1)`, taskID).Scan(&n)
	return n > 0, err
}
