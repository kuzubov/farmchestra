package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Serial tasks count good pieces (see Task.Pieces). A print of one remembers
// how many pieces its plate held (print_jobs.pieces) and how many of them
// count as good (print_jobs.good): all of them when it finishes, corrected by
// the person who takes them off the bed.

// jobCounted is what a finished print adds to the done count of its plate.
const jobCounted = `CASE WHEN pieces > 0 THEN good ELSE 1 END`

// Errors of serial prints.
var (
	ErrNotSerial   = errors.New("this print is not part of a serial task")
	ErrGoodPieces  = errors.New("the good pieces must be 0 to the pieces on the plate")
	ErrJobRunning  = errors.New("the print has not ended yet")
	ErrJobRejected = errors.New("this print is marked bad: undo that first")
)

func addDone(ctx context.Context, tx *sql.Tx, task int64, plate, n int) error {
	_, err := tx.ExecContext(ctx, `UPDATE task_plates SET done = MAX(0, done + ?) WHERE task_id = ? AND plate = ?`, n, task, plate)
	return err
}

// JobPieces tells how many pieces the plate of a serial print held and how
// many count as good (0, 0 for an ordinary print).
func (s *Store) JobPieces(ctx context.Context, id int64) (pieces, good int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT pieces, good FROM print_jobs WHERE id = ?`, id).Scan(&pieces, &good)
	return pieces, good, err
}

// CountTaskJob counts a finished print of a task: one print of an ordinary
// plate, every piece on the plate of a serial one.
func (s *Store) CountTaskJob(ctx context.Context, id int64) error {
	pieces, _, err := s.JobPieces(ctx, id)
	if err != nil {
		return err
	}
	if pieces > 0 {
		return s.SetJobGood(ctx, id, pieces, nil)
	}
	task, plate, err := s.JobTask(ctx, id)
	if err != nil || task == 0 {
		return err
	}
	return s.TaskPlatePrinted(ctx, task, plate)
}

// SetJobGood sets how many pieces of an ended serial print are good (also of
// a stopped one: some pieces may be saved) and corrects its task by the
// difference, so missing pieces are printed again. kinds are the good pieces
// of every kind for a print of a mixed task (good is then their sum); nil is
// enough when all or none are good.
func (s *Store) SetJobGood(ctx context.Context, id int64, good int, kinds []int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ended, rejected, kindText string
	var task int64
	var plate, pieces, old int
	if err := tx.QueryRowContext(ctx, `SELECT ended_at, rejected_at, task_id, task_plate, pieces, good, kinds FROM print_jobs WHERE id = ?`, id).
		Scan(&ended, &rejected, &task, &plate, &pieces, &old, &kindText); err != nil {
		return err
	}
	switch {
	case pieces == 0:
		return ErrNotSerial
	case ended == "":
		return ErrJobRunning
	case rejected != "":
		return ErrJobRejected
	}
	jk := parseJobKinds(kindText)
	if jk != nil {
		return s.setKindsGood(ctx, tx, id, task, plate, pieces, good, jk, kinds)
	}
	switch {
	case good < 0 || good > pieces:
		return fmt.Errorf("%w (%d)", ErrGoodPieces, pieces)
	case good == old:
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET good = ? WHERE id = ?`, good, id); err != nil {
		return err
	}
	if err := addDone(ctx, tx, task, plate, good-old); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.settleTask(ctx, task)
}

// SerialPrint is an ended print of a series.
type SerialPrint struct {
	Pieces, Good int // good: 0 when the print was found bad
	ProjectID    int64
	Path         string // the project file printed
	Kinds        []JobKind
}

// SerialPrints lists the ended prints of series that printed something, the
// newest first.
func (s *Store) SerialPrints(ctx context.Context) ([]SerialPrint, error) {
	kinds, err := s.kindReader(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT pieces, CASE WHEN rejected_at != '' THEN 0 ELSE good END, project_id, project_path, kinds, task_id,
		rejected_at != '' FROM print_jobs WHERE pieces > 0 AND ended_at != '' AND result IN ('finished', 'failed', 'canceled')
		AND (result = 'finished' OR end_progress != 0) ORDER BY ended_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SerialPrint
	for rows.Next() {
		var p SerialPrint
		var text string
		var task int64
		var rejected bool
		if err := rows.Scan(&p.Pieces, &p.Good, &p.ProjectID, &p.Path, &text, &task, &rejected); err != nil {
			return nil, err
		}
		p.Kinds = kinds.read(text, task)
		if rejected {
			for i := range p.Kinds {
				p.Kinds[i].Good = 0
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetTaskPerPlate sets how many pieces one print of a plate gives, by the
// printer model of the slicer project. Prints already sent keep their number.
func (s *Store) SetTaskPerPlate(ctx context.Context, task int64, plate int, per map[string]int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE task_plates SET per_plate = ? WHERE task_id = ? AND plate = ?`, perPlateText(per), task, plate)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTaskPlateGone
	}
	return nil
}

// LastPerPlate is what the newest serial task of a variant used: plate ->
// printer model -> pieces (empty when there was none).
func (s *Store) LastPerPlate(ctx context.Context, project int64, variant string) (map[int]map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT plate, per_plate FROM task_plates WHERE task_id =
		(SELECT MAX(id) FROM tasks WHERE project_id = ? AND variant = ? AND pieces > 0)`, project, variant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]map[string]int{}
	for rows.Next() {
		var plate int
		var per string
		if err := rows.Scan(&plate, &per); err != nil {
			return nil, err
		}
		m := map[string]int{}
		if per != "" {
			_ = json.Unmarshal([]byte(per), &m)
		}
		out[plate] = m
	}
	return out, rows.Err()
}
