package store

import (
	"context"
	"time"
)

// Power reading kinds.
const (
	PowerIdle  = "idle"  // watts drawn while on and not printing (no longer taken: set per model)
	PowerPrint = "print" // kWh a meter counted over one print
)

// PowerReading is one reading of a power meter on a printer's plug.
type PowerReading struct {
	ID        int64     `json:"id"`
	PrinterID string    `json:"printer_id"`
	Kind      string    `json:"kind"`
	Watts     float64   `json:"watts,omitempty"`
	KWh       float64   `json:"kwh,omitempty"`
	JobID     int64     `json:"job_id,omitempty"`
	Note      string    `json:"note"`
	At        time.Time `json:"at"`
	// Of the job (print readings): its name and print time.
	JobName  string    `json:"job_name,omitempty"`
	JobStart time.Time `json:"job_start,omitempty"`
	JobEnd   time.Time `json:"job_end,omitempty"`
}

// AddPowerReading stores a reading.
func (s *Store) AddPowerReading(ctx context.Context, r *PowerReading) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO power_readings (printer_id, kind, watts, kwh, job_id, note, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, r.PrinterID, r.Kind, r.Watts, r.KWh, r.JobID, r.Note, ts(r.At))
	if err != nil {
		return err
	}
	r.ID, err = res.LastInsertId()
	return err
}

// DeletePowerReading removes a reading made by mistake.
func (s *Store) DeletePowerReading(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM power_readings WHERE id = ?`, id)
	return err
}

// PowerReadings lists all readings, newest first.
func (s *Store) PowerReadings(ctx context.Context) ([]PowerReading, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.printer_id, r.kind, r.watts, r.kwh, r.job_id, r.note, r.created_at,
		COALESCE(j.name, ''), COALESCE(j.started_at, ''), COALESCE(j.ended_at, '')
		FROM power_readings r LEFT JOIN print_jobs j ON j.id = r.job_id AND r.job_id > 0
		ORDER BY r.created_at DESC, r.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PowerReading{}
	for rows.Next() {
		var r PowerReading
		var at, a, b string
		if err := rows.Scan(&r.ID, &r.PrinterID, &r.Kind, &r.Watts, &r.KWh, &r.JobID, &r.Note, &at, &r.JobName, &a, &b); err != nil {
			return nil, err
		}
		r.At, r.JobStart, r.JobEnd = parseTS(at), parseTS(a), parseTS(b)
		out = append(out, r)
	}
	return out, rows.Err()
}
