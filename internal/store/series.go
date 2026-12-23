package store

import (
	"context"
	"errors"
	"time"
)

// Series is a production run: one or more serial tasks (its rows, each a
// variant of a product and a number of good pieces) made together under one
// name. The queue prints the rows like any other task.
type Series struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
}

// ErrSeriesNotFound: no such series.
var ErrSeriesNotFound = errors.New("series not found")

// CreateSeries adds a series with its rows at the end of the queue.
func (s *Store) CreateSeries(ctx context.Context, sr *Series, rows []*Task) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if sr.CreatedAt.IsZero() {
		sr.CreatedAt = time.Now()
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO series (name, notes, created_at) VALUES (?, ?, ?)`, sr.Name, sr.Notes, ts(sr.CreatedAt))
	if err != nil {
		return err
	}
	if sr.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for _, t := range rows {
		t.SeriesID, t.Series = sr.ID, sr.Name
		if err := insertTask(ctx, tx, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListSeries returns the series, newest first.
func (s *Store) ListSeries(ctx context.Context) ([]Series, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, notes, created_at FROM series ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Series{}
	for rows.Next() {
		var sr Series
		var at string
		if err := rows.Scan(&sr.ID, &sr.Name, &sr.Notes, &at); err != nil {
			return nil, err
		}
		sr.CreatedAt = parseTS(at)
		out = append(out, sr)
	}
	return out, rows.Err()
}

// SeriesTaskIDs returns the rows of a series (task ids), in the order they
// were added.
func (s *Store) SeriesTaskIDs(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM tasks WHERE series_id = ? AND series_id > 0 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateSeries saves the name and notes.
func (s *Store) UpdateSeries(ctx context.Context, sr Series) error {
	res, err := s.db.ExecContext(ctx, `UPDATE series SET name = ?, notes = ? WHERE id = ?`, sr.Name, sr.Notes, sr.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSeriesNotFound
	}
	return nil
}

// SetSeriesPaused pauses or resumes the rows of a series not done yet.
func (s *Store) SetSeriesPaused(ctx context.Context, id int64, paused bool) error {
	status := TaskActive
	if paused {
		status = TaskPaused
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = ? WHERE series_id = ? AND series_id > 0 AND status != ?`, status, id, TaskDone)
	return err
}

// DeleteSeries removes a series and its rows (their prints keep their history).
func (s *Store) DeleteSeries(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM series WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSeriesNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE series_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
