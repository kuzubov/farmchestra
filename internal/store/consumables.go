package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// TubeName is the consumable a slot's "tube changed" records: the PTFE tube
// (with the feeder of the slot) wears with the filament fed through it.
const TubeName = "PTFE tube"

// Consumable is a part of a printer that wears and is replaced: a PTFE tube
// of an AMS slot, a wiper, the grease of the rails... The owner names them
// (none are made up). OnSlot ties one to an AMS slot (Unit, Slot): then only
// the prints through that slot count. Its work counts from InstalledAt.
type Consumable struct {
	ID          int64     `json:"id"`
	PrinterID   string    `json:"printer_id"`
	Name        string    `json:"name"`
	OnSlot      bool      `json:"on_slot,omitempty"`
	Unit        int       `json:"unit"`
	Slot        int       `json:"slot"`
	Note        string    `json:"note,omitempty"`
	LimitH      float64   `json:"limit_h"`
	LimitKg     float64   `json:"limit_kg"`
	InstalledAt time.Time `json:"installed_at"`
	RemovedAt   time.Time `json:"removed_at,omitzero"`
	// PurchaseItemID is the purchase line (kind "part") it came from (0 = not said).
	PurchaseItemID int64 `json:"purchase_item_id,omitempty"`
	// Work done while installed (ConsumableWork).
	Prints int     `json:"prints"`
	PrintS int64   `json:"print_s"`
	UsedG  float64 `json:"used_g"`
}

const consumableCols = `id, printer_id, name, on_slot, unit, slot, note, limit_h, limit_kg, installed_at, removed_at, purchase_item_id`

func scanConsumable(r interface{ Scan(...any) error }) (Consumable, error) {
	var c Consumable
	var in, out string
	err := r.Scan(&c.ID, &c.PrinterID, &c.Name, &c.OnSlot, &c.Unit, &c.Slot, &c.Note, &c.LimitH, &c.LimitKg, &in, &out, &c.PurchaseItemID)
	c.InstalledAt, c.RemovedAt = parseTS(in), parseTS(out)
	return c, err
}

// Consumables lists the consumables of a printer ("" = all printers): the
// ones on now first, with the work they did.
func (s *Store) Consumables(ctx context.Context, printerID string) ([]Consumable, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+consumableCols+` FROM consumables
		WHERE ? = '' OR printer_id = ? ORDER BY removed_at != '', printer_id, on_slot, unit, slot, name, installed_at DESC, id DESC`,
		printerID, printerID)
	if err != nil {
		return nil, err
	}
	out := []Consumable{}
	for rows.Next() {
		c, err := scanConsumable(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := s.consumableWork(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// consumableWork counts the ended prints of the printer made while the part
// was on (for a slot part: the prints that fed filament through its slot).
func (s *Store) consumableWork(ctx context.Context, c *Consumable) error {
	end := c.RemovedAt
	if end.IsZero() {
		end = time.Now().Add(time.Hour)
	}
	var err error
	c.Prints, c.PrintS, c.UsedG, err = s.printerWork(ctx, c.PrinterID, c.OnSlot, c.Unit, c.Slot, c.InstalledAt, end)
	return err
}

// printerWork counts the ended prints of a printer started in [from, to):
// how many, their time and the filament used (onSlot: only the prints that
// fed filament through that AMS slot, and only its grams).
func (s *Store) printerWork(ctx context.Context, printerID string, onSlot bool, unit, slot int, from, to time.Time) (int, int64, float64, error) {
	q := `SELECT j.id, j.started_at, j.ended_at, COALESCE(SUM(CASE WHEN f.used_g > 0 THEN f.used_g END), 0)
		FROM print_jobs j LEFT JOIN job_filaments f ON f.job_id = j.id`
	args := []any{}
	if onSlot {
		q += ` AND f.unit = ? AND f.slot = ?`
		args = append(args, unit, slot)
	}
	q += ` WHERE j.printer_id = ? AND j.ended_at != '' AND j.started_at >= ? AND j.started_at < ? GROUP BY j.id`
	args = append(args, printerID, ts(from), ts(to))
	if onSlot {
		q += ` HAVING COUNT(f.job_id) > 0`
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	var n int
	var secs int64
	var grams float64
	for rows.Next() {
		var id int64
		var a, b string
		var g float64
		if err := rows.Scan(&id, &a, &b, &g); err != nil {
			return 0, 0, 0, err
		}
		n++
		if x, y := parseTS(a), parseTS(b); y.After(x) {
			secs += int64(y.Sub(x).Seconds())
		}
		grams += g
	}
	return n, secs, grams, rows.Err()
}

// InstallConsumable records a part put on at c.InstalledAt; the one of the
// same name (and slot) on the printer before is taken off then.
func (s *Store) InstallConsumable(ctx context.Context, c *Consumable) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := installConsumable(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

func installConsumable(ctx context.Context, tx *sql.Tx, c *Consumable) error {
	at := ts(c.InstalledAt)
	if !c.OnSlot {
		c.Unit, c.Slot = 0, 0
	}
	if _, err := tx.ExecContext(ctx, `UPDATE consumables SET removed_at = ? WHERE printer_id = ? AND lower(name) = ?
		AND on_slot = ? AND unit = ? AND slot = ? AND removed_at = ''`,
		at, c.PrinterID, strings.ToLower(c.Name), c.OnSlot, c.Unit, c.Slot); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO consumables (printer_id, name, on_slot, unit, slot, note, limit_h, limit_kg,
		installed_at, purchase_item_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.PrinterID, c.Name, c.OnSlot, c.Unit, c.Slot, c.Note, c.LimitH, c.LimitKg, at, c.PurchaseItemID)
	if err != nil {
		return err
	}
	c.ID, err = res.LastInsertId()
	return err
}

// LastConsumable is the part of that name and slot on the printer now, to
// carry its limits over to the one replacing it.
func (s *Store) LastConsumable(ctx context.Context, printerID, name string, onSlot bool, unit, slot int) (*Consumable, error) {
	if !onSlot {
		unit, slot = 0, 0
	}
	c, err := scanConsumable(s.db.QueryRowContext(ctx, `SELECT `+consumableCols+` FROM consumables
		WHERE printer_id = ? AND lower(name) = ? AND on_slot = ? AND unit = ? AND slot = ? ORDER BY installed_at DESC, id DESC LIMIT 1`,
		printerID, strings.ToLower(name), onSlot, unit, slot))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateConsumable changes name, note, limits and the purchase line.
func (s *Store) UpdateConsumable(ctx context.Context, c Consumable) error {
	res, err := s.db.ExecContext(ctx, `UPDATE consumables SET name = ?, note = ?, limit_h = ?, limit_kg = ?, purchase_item_id = ?
		WHERE id = ?`, c.Name, c.Note, c.LimitH, c.LimitKg, c.PurchaseItemID, c.ID)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RemoveConsumable takes a part off without a new one (no longer tracked).
func (s *Store) RemoveConsumable(ctx context.Context, id int64, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE consumables SET removed_at = ? WHERE id = ? AND removed_at = ''`, ts(at), id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteConsumable forgets a record made by mistake.
func (s *Store) DeleteConsumable(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM consumables WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	return nil
}
