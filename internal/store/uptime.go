package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// ServerRun is a span of time the farm server was running.
type ServerRun struct {
	ID    int64
	Start time.Time
	Seen  time.Time // last time the run was known to be alive
}

// StartServerRun records the start of a run and returns its id.
func (s *Store) StartServerRun(ctx context.Context, at time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO server_runs (started_at, seen_at) VALUES (?, ?)`, ts(at), ts(at))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// TouchServerRun moves the "alive" mark of a run.
func (s *Store) TouchServerRun(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE server_runs SET seen_at = ? WHERE id = ?`, ts(at), id)
	return err
}

// AddServerRuns stores past runs (learned from the server log).
func (s *Store) AddServerRuns(ctx context.Context, runs []ServerRun) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range runs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO server_runs (started_at, seen_at) VALUES (?, ?)`, ts(r.Start), ts(r.Seen)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CountServerRuns is the number of runs recorded.
func (s *Store) CountServerRuns(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_runs`).Scan(&n)
	return n, err
}

// ServerRuns lists the runs that overlap [from, to), oldest first.
func (s *Store) ServerRuns(ctx context.Context, from, to time.Time) ([]ServerRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, started_at, seen_at FROM server_runs
		WHERE started_at < ? AND seen_at >= ? ORDER BY started_at, id`, ts(to), ts(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServerRun
	for rows.Next() {
		var r ServerRun
		var a, b string
		if err := rows.Scan(&r.ID, &a, &b); err != nil {
			return nil, err
		}
		r.Start, r.Seen = parseTS(a), parseTS(b)
		out = append(out, r)
	}
	return out, rows.Err()
}

// EventAt is the time and kind of a stored printer event.
type EventAt struct {
	PrinterID string
	Kind      string
	At        time.Time
}

// EventsOfKinds lists the events of the given kinds in [from, to), oldest first.
func (s *Store) EventsOfKinds(ctx context.Context, kinds []string, from, to time.Time) ([]EventAt, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := []any{ts(from), ts(to)}
	for _, k := range kinds {
		args = append(args, k)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, kind, ts FROM printer_events
		WHERE ts >= ? AND ts < ? AND kind IN (?`+strings.Repeat(",?", len(kinds)-1)+`) ORDER BY ts, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventAt
	for rows.Next() {
		var e EventAt
		var at string
		if err := rows.Scan(&e.PrinterID, &e.Kind, &at); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ConnectivityBefore returns, per printer, its last online/offline event before t.
func (s *Store) ConnectivityBefore(ctx context.Context, t time.Time) (map[string]Connectivity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, kind, ts FROM printer_events
		WHERE id IN (SELECT MAX(id) FROM printer_events WHERE kind IN ('online', 'offline') AND ts < ? GROUP BY printer_id)`, ts(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Connectivity{}
	for rows.Next() {
		var id, kind, at string
		if err := rows.Scan(&id, &kind, &at); err != nil {
			return nil, err
		}
		out[id] = Connectivity{Online: kind == "online", At: parseTS(at)}
	}
	return out, rows.Err()
}

// LastActivity is the time of the last printer event or print end in
// [from, to), zero if none.
func (s *Store) LastActivity(ctx context.Context, from, to time.Time) (time.Time, error) {
	var a, b sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT MAX(ts) FROM printer_events WHERE ts >= ?1 AND ts < ?2),
		(SELECT MAX(ended_at) FROM print_jobs WHERE ended_at >= ?1 AND ended_at < ?2)`, ts(from), ts(to)).Scan(&a, &b)
	if err != nil {
		return time.Time{}, err
	}
	t := parseTS(a.String)
	if u := parseTS(b.String); u.After(t) {
		t = u
	}
	return t, nil
}
