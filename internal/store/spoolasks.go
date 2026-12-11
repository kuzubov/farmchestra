package store

import (
	"context"
	"database/sql"
	"time"
)

// Answers to a spool question.
const (
	AnswerSame    = "same"    // the operator said: the same filament as before
	AnswerOther   = "other"   // the operator named another filament
	AnswerDefault = "default" // nobody answered: taken as the same
)

// SpoolAsk is a question to the operator about the spool in one slot.
type SpoolAsk struct {
	ID        int64     `json:"id"`
	PrinterID string    `json:"printer_id"`
	Unit      int       `json:"unit"`
	Slot      int       `json:"slot"`
	ExtID     int       `json:"ext_id,omitempty"`
	SlotName  string    `json:"slot_name"`
	JobID     int64     `json:"job_id,omitempty"` // -1: during a print without a farm record
	Reason    string    `json:"reason"`           // runout or changed
	CreatedAt time.Time `json:"created_at"`
	// What the slot held before, as far as the farm knows.
	PrevType    string `json:"prev_type,omitempty"`
	PrevBrand   string `json:"prev_brand,omitempty"`
	PrevColor   string `json:"prev_color,omitempty"`
	PrevProfile string `json:"prev_profile,omitempty"`
	// The answer: same, other or default (empty while open and unanswered).
	Answer     string    `json:"answer,omitempty"`
	AnsweredAt time.Time `json:"answered_at,omitzero"`
	Type       string    `json:"type,omitempty"`
	Brand      string    `json:"brand,omitempty"`
	Color      string    `json:"color,omitempty"`
	ProfileID  string    `json:"profile_id,omitempty"`
	ClosedAt   time.Time `json:"closed_at,omitzero"`
}

const spoolAskCols = `id, printer_id, unit, slot, ext_id, slot_name, job_id, reason, created_at, prev_type, prev_brand,
	prev_color, prev_profile, answer, answered_at, type, brand, color, profile_id, closed_at`

func scanSpoolAsk(r scanner) (SpoolAsk, error) {
	var a SpoolAsk
	var created, answered, closed string
	err := r.Scan(&a.ID, &a.PrinterID, &a.Unit, &a.Slot, &a.ExtID, &a.SlotName, &a.JobID, &a.Reason, &created,
		&a.PrevType, &a.PrevBrand, &a.PrevColor, &a.PrevProfile, &a.Answer, &answered, &a.Type, &a.Brand, &a.Color,
		&a.ProfileID, &closed)
	a.CreatedAt = parseTS(created)
	a.AnsweredAt = parseTS(answered)
	a.ClosedAt = parseTS(closed)
	return a, err
}

func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// AddSpoolAsk stores a new question and sets its id.
func (s *Store) AddSpoolAsk(ctx context.Context, a *SpoolAsk) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO spool_asks (printer_id, unit, slot, ext_id, slot_name, job_id,
		reason, created_at, prev_type, prev_brand, prev_color, prev_profile) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.PrinterID, a.Unit, a.Slot, a.ExtID, a.SlotName, a.JobID, a.Reason, timeText(a.CreatedAt),
		a.PrevType, a.PrevBrand, a.PrevColor, a.PrevProfile)
	if err != nil {
		return err
	}
	a.ID, err = res.LastInsertId()
	return err
}

// SaveSpoolAskAnswer stores the answer and the close time of a question.
func (s *Store) SaveSpoolAskAnswer(ctx context.Context, a *SpoolAsk) error {
	_, err := s.db.ExecContext(ctx, `UPDATE spool_asks SET answer = ?, answered_at = ?, type = ?, brand = ?, color = ?,
		profile_id = ?, closed_at = ? WHERE id = ?`, a.Answer, timeText(a.AnsweredAt), a.Type, a.Brand, a.Color,
		a.ProfileID, timeText(a.ClosedAt), a.ID)
	return err
}

// SpoolAsks returns the open questions and those closed since the given time,
// newest first.
func (s *Store) SpoolAsks(ctx context.Context, closedSince time.Time) ([]SpoolAsk, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+spoolAskCols+` FROM spool_asks
		WHERE closed_at = '' OR closed_at >= ? ORDER BY id DESC`, timeText(closedSince))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpoolAsk{}
	for rows.Next() {
		a, err := scanSpoolAsk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SpoolAsk returns one question.
func (s *Store) SpoolAsk(ctx context.Context, id int64) (*SpoolAsk, error) {
	a, err := scanSpoolAsk(s.db.QueryRowContext(ctx, `SELECT `+spoolAskCols+` FROM spool_asks WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}
