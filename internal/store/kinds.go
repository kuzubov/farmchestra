package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// A mixed task prints several kinds of product on one plate: every print has
// its own number of each, and the good ones are counted by kind.

// TaskKind is one kind of a mixed task: what it is made from, how many good
// pieces are asked for and how many there are.
type TaskKind struct {
	Name      string `json:"name"`
	ProjectID int64  `json:"project_id"` // the product and variant it was taken from
	Variant   string `json:"variant"`
	Pieces    int    `json:"pieces"`
	Done      int    `json:"done"`
	Spare     int    `json:"spare,omitempty"` // see Task.Spare
}

// JobKind are the pieces of one kind on the plate of a print, and the good ones.
type JobKind struct {
	Name   string `json:"name,omitempty"` // filled in for showing
	Pieces int    `json:"pieces"`
	Good   int    `json:"good"`
	// The product and variant it is, and the grams of one piece: kept with the
	// print, so that the reports still know them when the task is gone.
	ProjectID int64   `json:"project_id,omitempty"`
	Variant   string  `json:"variant,omitempty"`
	PieceG    float64 `json:"piece_g,omitempty"`
}

// Errors of mixed tasks.
var (
	ErrKindsNeeded = errors.New("the plate holds several kinds: say how many of each are good")
	ErrNoKind      = errors.New("the task has no such kind")
)

// newJobKinds is the text kept with a new print of a mixed task ("" for any
// other print).
func (s *Store) newJobKinds(ctx context.Context, j *Job) (string, error) {
	if len(j.TaskKinds) == 0 {
		return "", nil
	}
	kinds, err := s.taskKinds(ctx, j.TaskID)
	if err != nil {
		return "", err
	}
	out := make([]JobKind, len(j.TaskKinds))
	for i, n := range j.TaskKinds {
		out[i].Pieces = n
		if i < len(j.TaskKindG) {
			out[i].PieceG = j.TaskKindG[i]
		}
	}
	nameKinds(out, kinds[j.TaskID])
	return jobKindsText(out), nil
}

func jobKindsText(k []JobKind) string {
	k = append([]JobKind(nil), k...)
	for i := range k {
		k[i].Name = ""
	}
	b, _ := json.Marshal(k)
	return string(b)
}

func parseJobKinds(s string) []JobKind {
	var k []JobKind
	if s != "" {
		_ = json.Unmarshal([]byte(s), &k)
	}
	return k
}

// taskKinds reads the kinds of one task (0 = of all): task id -> kinds.
func (s *Store) taskKinds(ctx context.Context, task int64) (map[int64][]TaskKind, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, name, project_id, variant, pieces, done, spare FROM task_kinds
		WHERE ? = 0 OR task_id = ? ORDER BY task_id, kind`, task, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]TaskKind{}
	for rows.Next() {
		var id int64
		var k TaskKind
		if err := rows.Scan(&id, &k.Name, &k.ProjectID, &k.Variant, &k.Pieces, &k.Done, &k.Spare); err != nil {
			return nil, err
		}
		out[id] = append(out[id], k)
	}
	return out, rows.Err()
}

func nameKinds(jk []JobKind, kinds []TaskKind) {
	for i := range jk {
		if i < len(kinds) {
			jk[i].Name = kinds[i].Name
			if jk[i].ProjectID == 0 {
				jk[i].ProjectID, jk[i].Variant = kinds[i].ProjectID, kinds[i].Variant
			}
		}
	}
}

// JobKinds are the pieces of every kind on the plate of a print (nil when it
// is not of a mixed task).
func (s *Store) JobKinds(ctx context.Context, id int64) ([]JobKind, error) {
	var text string
	var task int64
	if err := s.db.QueryRowContext(ctx, `SELECT kinds, task_id FROM print_jobs WHERE id = ?`, id).Scan(&text, &task); err != nil {
		return nil, err
	}
	jk := parseJobKinds(text)
	if jk == nil {
		return nil, nil
	}
	kinds, err := s.taskKinds(ctx, task)
	nameKinds(jk, kinds[task])
	return jk, err
}

// kindReader reads the kinds of many prints with the products they are.
type kindReader map[int64][]TaskKind

func (s *Store) kindReader(ctx context.Context) (kindReader, error) { return s.taskKinds(ctx, 0) }

func (r kindReader) read(text string, task int64) []JobKind {
	jk := parseJobKinds(text)
	nameKinds(jk, r[task])
	return jk
}

// addJob adds what a print gave to its task plate, or takes it back: n is the
// good pieces (or 1 for an ordinary print) with the sign. A print of a mixed
// task counts by kind.
func addJob(ctx context.Context, tx *sql.Tx, id, task int64, plate, n int) error {
	var text string
	if err := tx.QueryRowContext(ctx, `SELECT kinds FROM print_jobs WHERE id = ?`, id).Scan(&text); err != nil {
		return err
	}
	jk := parseJobKinds(text)
	if jk == nil {
		return addDone(ctx, tx, task, plate, n)
	}
	add := make([]int, len(jk))
	for i, k := range jk {
		if add[i] = k.Good; n < 0 {
			add[i] = -k.Good
		}
	}
	return addKinds(ctx, tx, task, plate, add)
}

func addKinds(ctx context.Context, tx *sql.Tx, task int64, plate int, add []int) error {
	for i, n := range add {
		if n == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE task_kinds SET done = MAX(0, done + ?) WHERE task_id = ? AND kind = ?`, n, task, i+1); err != nil {
			return err
		}
	}
	return sumKinds(ctx, tx, task, plate)
}

// sumKinds writes the sums of the kinds into the plate of a mixed task. More
// of one kind than asked does not stand in for another.
func sumKinds(ctx context.Context, tx *sql.Tx, task int64, plate int) error {
	_, err := tx.ExecContext(ctx, `UPDATE task_plates SET
		copies = (SELECT SUM(pieces) FROM task_kinds k WHERE k.task_id = task_plates.task_id),
		done = (SELECT SUM(MIN(done, pieces)) FROM task_kinds k WHERE k.task_id = task_plates.task_id)
		WHERE task_id = ? AND plate = ? AND EXISTS (SELECT 1 FROM task_kinds k WHERE k.task_id = task_plates.task_id)`, task, plate)
	return err
}

func clearJobKinds(ctx context.Context, tx *sql.Tx, id int64) error {
	var text string
	if err := tx.QueryRowContext(ctx, `SELECT kinds FROM print_jobs WHERE id = ?`, id).Scan(&text); err != nil {
		return err
	}
	jk := parseJobKinds(text)
	if jk == nil {
		return nil
	}
	for i := range jk {
		jk[i].Good = 0
	}
	_, err := tx.ExecContext(ctx, `UPDATE print_jobs SET kinds = ? WHERE id = ?`, jobKindsText(jk), id)
	return err
}

// setKindsGood is SetJobGood for a print of a mixed task; it ends tx.
func (s *Store) setKindsGood(ctx context.Context, tx *sql.Tx, id, task int64, plate, pieces, good int, jk []JobKind, kinds []int) error {
	if kinds == nil {
		kinds = make([]int, len(jk))
		switch good {
		case 0:
		case pieces:
			for i, k := range jk {
				kinds[i] = k.Pieces
			}
		default:
			return ErrKindsNeeded
		}
	}
	if len(kinds) != len(jk) {
		return ErrKindsNeeded
	}
	add, sum := make([]int, len(jk)), 0
	for i, n := range kinds {
		if n < 0 || n > jk[i].Pieces {
			return fmt.Errorf("%w (%d)", ErrGoodPieces, jk[i].Pieces)
		}
		add[i], jk[i].Good, sum = n-jk[i].Good, n, sum+n
	}
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET good = ?, kinds = ? WHERE id = ?`, sum, jobKindsText(jk), id); err != nil {
		return err
	}
	if err := addKinds(ctx, tx, task, plate, add); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.settleTask(ctx, task)
}

// SetTaskKind sets how many good pieces of a kind (from 1) are asked for.
func (s *Store) SetTaskKind(ctx context.Context, task int64, kind, pieces int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE task_kinds SET pieces = ? WHERE task_id = ? AND kind = ?`, pieces, task, kind)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoKind
	}
	if err := sumKinds(ctx, tx, task, 1); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.settleTask(ctx, task)
}

// KindsPrinting counts the pieces of every kind on the running prints of the
// mixed tasks: task id -> pieces by kind.
func (s *Store) KindsPrinting(ctx context.Context) (map[int64][]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, kinds FROM print_jobs WHERE task_id > 0 AND ended_at = '' AND kinds != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int{}
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		for i, k := range parseJobKinds(text) {
			for len(out[id]) <= i {
				out[id] = append(out[id], 0)
			}
			out[id][i] += k.Pieces
		}
	}
	return out, rows.Err()
}
