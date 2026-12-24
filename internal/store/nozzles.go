package store

import (
	"context"
	"database/sql"
	"math"
	"strings"
	"time"
)

// Nozzle is a nozzle a person put on a printer extruder. Its work (hours,
// filament) is counted from the prints made on that extruder while it was
// installed; nothing is counted before a nozzle is recorded.
type Nozzle struct {
	ID        int64   `json:"id"`
	PrinterID string  `json:"printer_id"`
	Extruder  int     `json:"extruder"` // printer extruder id (0 on single-nozzle printers)
	Diameter  float64 `json:"diameter"`
	Type      string  `json:"type"` // e.g. hardened steel, as the person or the printer says
	Note      string  `json:"note,omitempty"`
	// Limits set by the owner for a countdown to the change (0 = none): print
	// hours and kilograms of filament. Makers publish no service life.
	LimitH      float64   `json:"limit_h"`
	LimitKg     float64   `json:"limit_kg"`
	InstalledAt time.Time `json:"installed_at"`
	RemovedAt   time.Time `json:"removed_at,omitzero"`
	// PurchaseItemID is the purchase line the nozzle came from (0 = not said).
	PurchaseItemID int64 `json:"purchase_item_id,omitempty"`
	// Work done while installed (filled by NozzleWork).
	Prints int     `json:"prints"`
	PrintS int64   `json:"print_s"`
	UsedG  float64 `json:"used_g"`
	UsedM  float64 `json:"used_m"`
	// WearG is UsedG with the grams of hard-wearing filaments counted
	// several times (WearRules); the kilogram limit counts it.
	WearG float64 `json:"wear_g"`
	// UsedMApprox: some lengths were worked out from grams (the printer and
	// the slicer gave only the weight).
	UsedMApprox bool `json:"used_m_approx,omitempty"`
}

const nozzleCols = `id, printer_id, extruder, diameter, type, note, limit_h, limit_kg, installed_at, removed_at, purchase_item_id`

func scanNozzle(r scanner) (*Nozzle, error) {
	var n Nozzle
	var in, out string
	if err := r.Scan(&n.ID, &n.PrinterID, &n.Extruder, &n.Diameter, &n.Type, &n.Note, &n.LimitH, &n.LimitKg, &in, &out, &n.PurchaseItemID); err != nil {
		return nil, err
	}
	n.InstalledAt, n.RemovedAt = parseTS(in), parseTS(out)
	return &n, nil
}

// AllNozzles returns the nozzles of all printers with their work: the
// installed ones first, then the removed ones, newest first.
func (s *Store) AllNozzles(ctx context.Context) ([]Nozzle, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nozzleCols+` FROM nozzles
		ORDER BY removed_at != '', printer_id, extruder, installed_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	var all []Nozzle
	for rows.Next() {
		n, err := scanNozzle(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, *n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byPrinter := map[string][]int{}
	for i, n := range all {
		byPrinter[n.PrinterID] = append(byPrinter[n.PrinterID], i)
	}
	for _, idx := range byPrinter {
		list := make([]Nozzle, len(idx))
		for k, i := range idx {
			list[k] = all[i]
		}
		if err := s.NozzleWork(ctx, list); err != nil {
			return nil, err
		}
		for k, i := range idx {
			all[i] = list[k]
		}
	}
	if all == nil {
		all = []Nozzle{}
	}
	return all, nil
}

// Nozzles returns the nozzles of a printer: the installed ones first (by
// extruder), then the removed ones, newest first.
func (s *Store) Nozzles(ctx context.Context, printerID string) ([]Nozzle, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nozzleCols+` FROM nozzles WHERE printer_id = ?
		ORDER BY removed_at != '', extruder, installed_at DESC, id DESC`, printerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Nozzle{}
	for rows.Next() {
		n, err := scanNozzle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// InstallNozzle records a nozzle put on an extruder at n.InstalledAt; the one
// installed there before is taken off at that time.
func (s *Store) InstallNozzle(ctx context.Context, n *Nozzle) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := ts(n.InstalledAt)
	if _, err := tx.ExecContext(ctx, `UPDATE nozzles SET removed_at = ? WHERE printer_id = ? AND extruder = ? AND removed_at = ''`,
		at, n.PrinterID, n.Extruder); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO nozzles (printer_id, extruder, diameter, type, note, limit_h, limit_kg, installed_at, purchase_item_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, n.PrinterID, n.Extruder, n.Diameter, n.Type, n.Note, n.LimitH, n.LimitKg, at, n.PurchaseItemID)
	if err != nil {
		return err
	}
	if n.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateNozzle changes what a person may correct: type, diameter, note,
// limits, the purchase line.
func (s *Store) UpdateNozzle(ctx context.Context, n Nozzle) error {
	res, err := s.db.ExecContext(ctx, `UPDATE nozzles SET diameter = ?, type = ?, note = ?, limit_h = ?, limit_kg = ?, purchase_item_id = ?
		WHERE id = ?`, n.Diameter, n.Type, n.Note, n.LimitH, n.LimitKg, n.PurchaseItemID, n.ID)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RemoveNozzle takes a nozzle off without putting another one on.
func (s *Store) RemoveNozzle(ctx context.Context, id int64, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE nozzles SET removed_at = ? WHERE id = ? AND removed_at = ''`, ts(at), id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// NozzleWork fills in the work of the nozzles of one printer: the ended
// prints on their extruder while they were installed. A print counts for the
// extruders its filaments went through; when that is not known (a print
// started at the printer) it counts for every extruder.
func (s *Store) NozzleWork(ctx context.Context, list []Nozzle) error {
	if len(list) == 0 {
		return nil
	}
	type fil struct {
		extruder int
		g, m     float64
		kind     string
		factor   float64
	}
	type job struct {
		start, end time.Time
		fils       []fil
	}
	printerID := list[0].PrinterID
	rules, err := s.WearRules(ctx)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, started_at, ended_at FROM print_jobs
		WHERE printer_id = ? AND ended_at != '' ORDER BY id`, printerID)
	if err != nil {
		return err
	}
	jobs := map[int64]*job{}
	var order []int64
	for rows.Next() {
		var id int64
		var a, b string
		if err := rows.Scan(&id, &a, &b); err != nil {
			rows.Close()
			return err
		}
		jobs[id] = &job{start: parseTS(a), end: parseTS(b)}
		order = append(order, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	frows, err := s.db.QueryContext(ctx, `SELECT f.job_id, f.extruder, f.used_g, f.used_m,
		CASE WHEN f.loaded_type != '' THEN f.loaded_type ELSE f.type END, f.loaded_brand, f.preset
		FROM job_filaments f JOIN print_jobs j ON j.id = f.job_id WHERE j.printer_id = ?`, printerID)
	if err != nil {
		return err
	}
	for frows.Next() {
		var id int64
		var f fil
		var brand, preset string
		if err := frows.Scan(&id, &f.extruder, &f.g, &f.m, &f.kind, &brand, &preset); err != nil {
			frows.Close()
			return err
		}
		f.factor = wearFactor(rules, f.kind, brand, preset)
		if j := jobs[id]; j != nil {
			j.fils = append(j.fils, f)
		}
	}
	frows.Close()
	if err := frows.Err(); err != nil {
		return err
	}
	for i := range list {
		n := &list[i]
		n.Prints, n.PrintS, n.UsedG, n.UsedM, n.WearG, n.UsedMApprox = 0, 0, 0, 0, 0, false
		for _, id := range order {
			j := jobs[id]
			if j.start.Before(n.InstalledAt) || (!n.RemovedAt.IsZero() && !j.start.Before(n.RemovedAt)) {
				continue
			}
			known, mine := false, false
			for _, f := range j.fils {
				if f.extruder >= 0 {
					known = true
					mine = mine || f.extruder == n.Extruder
				}
			}
			if known && !mine {
				continue
			}
			n.Prints++
			if j.end.After(j.start) {
				n.PrintS += int64(j.end.Sub(j.start).Seconds())
			}
			for _, f := range j.fils {
				if (known && f.extruder != n.Extruder) || f.g < 0 {
					continue
				}
				n.UsedG += f.g
				n.WearG += f.g * f.factor
				switch {
				case f.m > 0:
					n.UsedM += f.m
				case f.g > 0:
					n.UsedM += f.g / GramsPerMetre(f.kind)
					n.UsedMApprox = true
				}
			}
		}
	}
	return nil
}

// GramsPerMetre is the weight of one metre of 1.75 mm filament of a material
// (typical densities); used only when a length is not reported.
func GramsPerMetre(kind string) float64 {
	density := 1.24 // PLA
	k := strings.ToUpper(kind)
	switch {
	case strings.HasPrefix(k, "PETG"), strings.HasPrefix(k, "PET"):
		density = 1.27
	case strings.HasPrefix(k, "ABS"):
		density = 1.04
	case strings.HasPrefix(k, "ASA"):
		density = 1.07
	case strings.HasPrefix(k, "TPU"):
		density = 1.21
	case strings.HasPrefix(k, "PC"):
		density = 1.20
	case strings.HasPrefix(k, "PA"):
		density = 1.14
	}
	r := 0.175 / 2 // cm
	return math.Pi * r * r * 100 * density
}
