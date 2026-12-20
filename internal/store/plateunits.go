package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// PlateUnit is one physical build plate: its type, a name the owner gives it
// (written on it or not), its sides and, later, the mark a camera can read.
type PlateUnit struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // plate type id (package plates)
	Name string `json:"name"`
	// Mark is a code on the plate that tells it from the others of its type
	// (for a camera; "" = none). Unique among the plates.
	Mark  string `json:"mark,omitempty"`
	Sides int    `json:"sides"` // 1 or 2 printing sides
	// HomePrinter is the printer the plate belongs to ("" = any): when the
	// printer reads a plate type it has one plate of, that plate is it.
	HomePrinter  string    `json:"home_printer,omitempty"`
	LastSide     int       `json:"last_side,omitempty"`
	AddedAt      time.Time `json:"added_at"`
	RetiredAt    time.Time `json:"retired_at,omitzero"`
	RetireReason string    `json:"retire_reason,omitempty"`
	Note         string    `json:"note,omitempty"`
	// PurchaseItemID is the purchase line the plate came from (0 = not said).
	PurchaseItemID int64 `json:"purchase_item_id,omitempty"`
}

// ErrMarkTaken is returned when another plate has the mark.
var ErrMarkTaken = errors.New("another plate has this mark")

const plateUnitCols = `id, type, name, mark, sides, home_printer, last_side, added_at, retired_at, retire_reason, note, purchase_item_id`

func scanPlateUnit(sc interface{ Scan(...any) error }) (PlateUnit, error) {
	var u PlateUnit
	var added, retired string
	err := sc.Scan(&u.ID, &u.Type, &u.Name, &u.Mark, &u.Sides, &u.HomePrinter, &u.LastSide, &added, &retired, &u.RetireReason, &u.Note, &u.PurchaseItemID)
	u.AddedAt, u.RetiredAt = parseTS(added), parseTS(retired)
	return u, err
}

func (s *Store) markFree(ctx context.Context, mark string, id int64) error {
	if mark == "" {
		return nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM plate_units WHERE mark = ? AND id <> ?`, mark, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrMarkTaken
	}
	return nil
}

// AddPlateUnit records a new plate.
func (s *Store) AddPlateUnit(ctx context.Context, u *PlateUnit) error {
	if err := s.markFree(ctx, u.Mark, 0); err != nil {
		return err
	}
	if u.AddedAt.IsZero() {
		u.AddedAt = time.Now()
	}
	r, err := s.db.ExecContext(ctx, `INSERT INTO plate_units (type, name, mark, sides, home_printer, added_at, note, purchase_item_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, u.Type, u.Name, u.Mark, u.Sides, u.HomePrinter, ts(u.AddedAt), u.Note, u.PurchaseItemID)
	if err != nil {
		return err
	}
	u.ID, err = r.LastInsertId()
	return err
}

// UpdatePlateUnit changes the name, mark, sides, home printer and note of a plate.
func (s *Store) UpdatePlateUnit(ctx context.Context, u PlateUnit) error {
	if err := s.markFree(ctx, u.Mark, u.ID); err != nil {
		return err
	}
	r, err := s.db.ExecContext(ctx, `UPDATE plate_units SET name = ?, mark = ?, sides = ?, home_printer = ?, note = ?, purchase_item_id = ?
		WHERE id = ?`, u.Name, u.Mark, u.Sides, u.HomePrinter, u.Note, u.PurchaseItemID, u.ID)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RetirePlateUnit marks a plate thrown away (at zero: back in use). A retired
// plate leaves the printer it was on.
func (s *Store) RetirePlateUnit(ctx context.Context, id int64, at time.Time, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	when := ""
	if !at.IsZero() {
		when = ts(at)
	} else {
		reason = ""
	}
	r, err := tx.ExecContext(ctx, `UPDATE plate_units SET retired_at = ?, retire_reason = ? WHERE id = ?`, when, reason, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if when != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE printer_plate SET unit = 0, side = 0, unit_how = '' WHERE unit = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeletePlateUnit removes a plate entered by mistake: only one no print was on.
func (s *Store) DeletePlateUnit(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM print_jobs WHERE plate_unit = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errors.New("prints were made on this plate: retire it instead")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE printer_plate SET unit = 0, side = 0, unit_how = '' WHERE unit = ?`, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM plate_units WHERE id = ?`, id)
	return err
}

// PlateUnit gives one plate (nil when there is none).
func (s *Store) PlateUnit(ctx context.Context, id int64) (*PlateUnit, error) {
	u, err := scanPlateUnit(s.db.QueryRowContext(ctx, `SELECT `+plateUnitCols+` FROM plate_units WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// PlateUnits lists all plates, the ones in use first, by type and name.
func (s *Store) PlateUnits(ctx context.Context) ([]PlateUnit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+plateUnitCols+` FROM plate_units ORDER BY retired_at <> '', type, name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlateUnit{}
	for rows.Next() {
		u, err := scanPlateUnit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// PlateSideUse is what one side of a plate printed.
type PlateSideUse struct {
	Side     int                `json:"side"` // 0 = side not known
	Prints   int                `json:"prints"`
	Finished int                `json:"finished"`
	Failed   int                `json:"failed"` // failed or canceled
	Hours    float64            `json:"hours"`
	Grams    map[string]float64 `json:"grams"` // per material (PLA, PETG, ...)
}

// PlateUse is what a plate printed: in all and per side.
type PlateUse struct {
	Unit     int64          `json:"unit"`
	Total    PlateSideUse   `json:"total"`
	Sides    []PlateSideUse `json:"sides"`
	Printers []string       `json:"printers"` // printer ids it printed on
	FirstAt  time.Time      `json:"first_at,omitzero"`
	LastAt   time.Time      `json:"last_at,omitzero"`
}

// PlateUses counts the prints of every plate. Grams: what the printer
// reported, else the slicer's estimate (times the progress for a print that
// did not finish).
func (s *Store) PlateUses(ctx context.Context) (map[int64]*PlateUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT j.id, j.plate_unit, j.plate_side, j.printer_id, j.result, j.started_at, j.ended_at,
		j.end_progress, COALESCE(f.type, ''), COALESCE(f.loaded_type, ''), COALESCE(f.est_g, 0), COALESCE(f.used_g, 0)
		FROM print_jobs j LEFT JOIN job_filaments f ON f.job_id = j.id WHERE j.plate_unit > 0 ORDER BY j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*PlateUse{}
	seen := map[int64]bool{}
	printers := map[int64]map[string]bool{}
	for rows.Next() {
		var job, unit int64
		var side, progress int
		var printerID, result, started, ended, typ, loaded string
		var estG, usedG float64
		if err := rows.Scan(&job, &unit, &side, &printerID, &result, &started, &ended, &progress, &typ, &loaded, &estG, &usedG); err != nil {
			return nil, err
		}
		u := out[unit]
		if u == nil {
			u = &PlateUse{Unit: unit, Total: PlateSideUse{Grams: map[string]float64{}}}
			out[unit] = u
			printers[unit] = map[string]bool{}
		}
		var sd *PlateSideUse
		for i := range u.Sides {
			if u.Sides[i].Side == side {
				sd = &u.Sides[i]
			}
		}
		if sd == nil {
			u.Sides = append(u.Sides, PlateSideUse{Side: side, Grams: map[string]float64{}})
			sd = &u.Sides[len(u.Sides)-1]
		}
		if !seen[job] {
			seen[job] = true
			start, end := parseTS(started), parseTS(ended)
			for _, x := range []*PlateSideUse{&u.Total, sd} {
				x.Prints++
				switch result {
				case "finished":
					x.Finished++
				case "failed", "canceled":
					x.Failed++
				}
				if !end.IsZero() && end.After(start) {
					x.Hours += end.Sub(start).Hours()
				}
			}
			printers[unit][printerID] = true
			if u.FirstAt.IsZero() || start.Before(u.FirstAt) {
				u.FirstAt = start
			}
			if start.After(u.LastAt) {
				u.LastAt = start
			}
		}
		g := usedG
		if g <= 0 {
			g = estG
			if result != "finished" && result != "" && progress >= 0 && progress < 100 {
				g = estG * float64(progress) / 100
			}
		}
		material := strings.ToUpper(strings.TrimSpace(loaded))
		if material == "" {
			material = strings.ToUpper(strings.TrimSpace(typ))
		}
		if g > 0 && material != "" {
			u.Total.Grams[material] += g
			sd.Grams[material] += g
		}
	}
	for unit, u := range out {
		for id := range printers[unit] {
			u.Printers = append(u.Printers, id)
		}
		sort.Strings(u.Printers)
		sort.Slice(u.Sides, func(a, b int) bool { return u.Sides[a].Side < u.Sides[b].Side })
	}
	return out, rows.Err()
}
