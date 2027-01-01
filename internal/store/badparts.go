package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A finished print may be good but for some of the things on its plate (one
// letter of a set). They are recorded with the print, and the task can get a
// plate more that prints only them (TaskPlate.Of): the print itself counts.

// PartRef names a thing on a plate of a slicer project (projects.PlatePart).
type PartRef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// BadParts are things of one print found bad at one time.
type BadParts struct {
	ID     int64     `json:"id"`
	JobID  int64     `json:"job_id"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	Parts  []PartRef `json:"parts"`
	Share  float64   `json:"share"` // their part of the material on the plate, 0..1
	// Plate is the plate of the task that prints them again (0 = not printed again).
	Plate int `json:"plate,omitempty"`
}

// ErrPartsBad is returned when all the things named are marked bad already.
var ErrPartsBad = errors.New("these are marked bad already")

// partPlateStep: the plates of a task that print some things of plate n again
// are numbered n+1000, n+2000, ...
const partPlateStep = 1000

func partsText(p []PartRef) string {
	if len(p) == 0 {
		return ""
	}
	b, _ := json.Marshal(p)
	return string(b)
}

func parseParts(s string) []PartRef {
	var p []PartRef
	if s != "" {
		_ = json.Unmarshal([]byte(s), &p)
	}
	return p
}

// PartLabels joins the names of things for a text.
func PartLabels(p []PartRef) string {
	var l []string
	for _, x := range p {
		l = append(l, x.Label)
	}
	return strings.Join(l, ", ")
}

// MarkPartsBad records that some things of a finished print are bad. The
// print still counts for its plate. reprint: the task gets a plate that prints
// only them, or one more copy of it, and is open again.
func (s *Store) MarkPartsBad(ctx context.Context, b *BadParts, reprint bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var result, rejected string
	var task int64
	var plate, pieces int
	if err := tx.QueryRowContext(ctx, `SELECT result, rejected_at, task_id, task_plate, pieces FROM print_jobs WHERE id = ?`, b.JobID).
		Scan(&result, &rejected, &task, &plate, &pieces); err != nil {
		return err
	}
	switch {
	case result != "finished":
		return fmt.Errorf("only a finished print can be marked (this one: %s)", result)
	case rejected != "":
		return ErrJobRejected
	case pieces > 0:
		return fmt.Errorf("the products of a series are counted: say how many are good")
	}
	have, err := badParts(ctx, tx, `job_id = ?`, b.JobID)
	if err != nil {
		return err
	}
	for _, h := range have {
		for _, p := range h.Parts {
			b.Parts = slices.DeleteFunc(b.Parts, func(x PartRef) bool { return x.Key == p.Key })
		}
	}
	if len(b.Parts) == 0 {
		return ErrPartsBad
	}
	b.Plate = 0
	if reprint && task > 0 {
		if b.Plate, err = addPartPlate(ctx, tx, task, plate, b.Parts, b.Share); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO bad_parts (job_id, at, reason, parts, share, plate) VALUES (?, ?, ?, ?, ?, ?)`,
		b.JobID, ts(b.At), b.Reason, partsText(b.Parts), b.Share, b.Plate)
	if err != nil {
		return err
	}
	if b.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if b.Plate > 0 {
		return s.settleTask(ctx, task)
	}
	return nil
}

// addPartPlate asks for one more print of some things of a task plate; plate
// may itself be such a plate. It returns the number of the plate that does it.
func addPartPlate(ctx context.Context, tx *sql.Tx, task int64, plate int, parts []PartRef, share float64) (int, error) {
	of := plate % partPlateStep
	rows, err := tx.QueryContext(ctx, `SELECT plate, parts FROM task_plates WHERE task_id = ? AND (plate = ? OR of_plate = ?) ORDER BY plate`, task, of, of)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	keys := func(p []PartRef) []string {
		var l []string
		for _, x := range p {
			l = append(l, x.Key)
		}
		slices.Sort(l)
		return l
	}
	last, found := 0, 0
	for rows.Next() {
		var n int
		var text string
		if err := rows.Scan(&n, &text); err != nil {
			return 0, err
		}
		last = n
		if n != of && slices.Equal(keys(parseParts(text)), keys(parts)) {
			found = n
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	if last == 0 {
		return 0, ErrTaskPlateGone // the task was deleted, or never had it
	}
	if found > 0 {
		_, err := tx.ExecContext(ctx, `UPDATE task_plates SET copies = copies + 1 WHERE task_id = ? AND plate = ?`, task, found)
		return found, err
	}
	n := last + partPlateStep
	_, err = tx.ExecContext(ctx, `INSERT INTO task_plates (task_id, plate, copies, done, of_plate, parts, share) VALUES (?, ?, 1, 0, ?, ?, ?)`,
		task, n, of, partsText(parts), share)
	return n, err
}

// UnmarkPartsBad takes back a mark made by mistake: the plate that prints the
// things again is asked for one time less. A print of it already made or
// running stays.
func (s *Store) UnmarkPartsBad(ctx context.Context, id int64) (*BadParts, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	list, err := badParts(ctx, tx, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotRejected
	}
	task, err := dropBadParts(ctx, tx, list)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if task > 0 {
		err = s.settleTask(ctx, task)
	}
	return &list[0], err
}

// dropBadParts removes marks of one print and what they asked for.
func dropBadParts(ctx context.Context, tx *sql.Tx, list []BadParts) (task int64, err error) {
	for _, b := range list {
		if err := tx.QueryRowContext(ctx, `SELECT task_id FROM print_jobs WHERE id = ?`, b.JobID).Scan(&task); err != nil {
			return 0, err
		}
		if b.Plate > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE task_plates SET copies = MAX(0, copies - 1) WHERE task_id = ? AND plate = ?`, task, b.Plate); err != nil {
				return 0, err
			}
			// Asked for by nobody and never printed: gone.
			if _, err := tx.ExecContext(ctx, `DELETE FROM task_plates WHERE task_id = ? AND plate = ? AND of_plate > 0 AND copies = 0 AND done = 0
				AND NOT EXISTS (SELECT 1 FROM print_jobs j WHERE j.task_id = task_plates.task_id AND j.task_plate = task_plates.plate)`, task, b.Plate); err != nil {
				return 0, err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM bad_parts WHERE id = ?`, b.ID); err != nil {
			return 0, err
		}
	}
	return task, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func badParts(ctx context.Context, q querier, where string, args ...any) ([]BadParts, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, job_id, at, reason, parts, share, plate FROM bad_parts WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BadParts
	for rows.Next() {
		var b BadParts
		var at, parts string
		if err := rows.Scan(&b.ID, &b.JobID, &at, &b.Reason, &parts, &b.Share, &b.Plate); err != nil {
			return nil, err
		}
		b.At, b.Parts = parseTS(at), parseParts(parts)
		out = append(out, b)
	}
	return out, rows.Err()
}

// JobBadParts are the things of some prints found bad, by print.
func (s *Store) JobBadParts(ctx context.Context, jobs []int64) (map[int64][]BadParts, error) {
	ids, _ := json.Marshal(jobs)
	list, err := badParts(ctx, s.db, `job_id IN (SELECT value FROM json_each(?))`, string(ids))
	out := map[int64][]BadParts{}
	for _, b := range list {
		out[b.JobID] = append(out[b.JobID], b)
	}
	return out, err
}

// JobPlateRef is where a print came from.
type JobPlateRef struct {
	ProjectID, FileID, TaskID int64
	Plate                     int       // of the slicer project
	Only                      []PartRef // printed only these (nil = the whole plate)
	Pieces                    int       // of a serial print
	Result                    string
	Rejected                  bool
	Name, PrinterID           string
	Path                      string // of the slicer project
	Replaced                  bool   // another project took its place under the same name since
}

// JobPlate tells which plate of which project file a print was.
func (s *Store) JobPlate(ctx context.Context, id int64) (JobPlateRef, error) {
	var r JobPlateRef
	var plate int
	var parts, started, replaced string
	err := s.db.QueryRowContext(ctx, `SELECT j.project_id, j.project_file_id, j.task_id, j.task_plate, j.plate, j.pieces, j.result, j.rejected_at != '',
		j.name, j.printer_id, COALESCE((SELECT tp.parts FROM task_plates tp WHERE tp.task_id = j.task_id AND tp.plate = j.task_plate), ''),
		j.project_path, j.started_at, COALESCE((SELECT f.replaced_at FROM project_files f WHERE f.id = j.project_file_id), '')
		FROM print_jobs j WHERE j.id = ?`, id).
		Scan(&r.ProjectID, &r.FileID, &r.TaskID, &plate, &r.Plate, &r.Pieces, &r.Result, &r.Rejected, &r.Name, &r.PrinterID, &parts, &r.Path, &started, &replaced)
	r.Replaced = replaced != "" && parseTS(started).Before(parseTS(replaced))
	if r.Plate == 0 {
		r.Plate = plate % partPlateStep
	}
	r.Only = parseParts(parts)
	return r, err
}
