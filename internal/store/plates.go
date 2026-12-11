package store

import (
	"context"
	"time"
)

// PrinterPlate is the build plate the farm believes is on a printer.
type PrinterPlate struct {
	PrinterID string
	Plate     string // plate type id (package plates)
	Source    string // manual, printer, camera
	Code      string // marker code the printer read
	At        time.Time
	// Unit is the plate itself (plate_units id, 0 = not known), Side its
	// side up (1 or 2, 0 = not known), UnitHow how the farm knows it.
	Unit    int64
	Side    int
	UnitHow string
}

// SetPrinterPlate records the plate on a printer.
func (s *Store) SetPrinterPlate(ctx context.Context, p PrinterPlate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if p.Unit > 0 { // a plate is on one printer at a time
		if _, err := tx.ExecContext(ctx, `UPDATE printer_plate SET unit = 0, side = 0, unit_how = '' WHERE unit = ? AND printer_id <> ?`,
			p.Unit, p.PrinterID); err != nil {
			return err
		}
		if p.Side > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE plate_units SET last_side = ? WHERE id = ?`, p.Side, p.Unit); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO printer_plate (printer_id, plate, source, code, at, unit, side, unit_how) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(printer_id) DO UPDATE SET plate = excluded.plate, source = excluded.source, code = excluded.code, at = excluded.at,
		unit = excluded.unit, side = excluded.side, unit_how = excluded.unit_how`,
		p.PrinterID, p.Plate, p.Source, p.Code, p.At.UTC().Format(time.RFC3339Nano), p.Unit, p.Side, p.UnitHow); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearPrinterPlate forgets the plate on a printer.
func (s *Store) ClearPrinterPlate(ctx context.Context, printerID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM printer_plate WHERE printer_id = ?`, printerID)
	return err
}

// PrinterPlates lists the known plates of all printers.
func (s *Store) PrinterPlates(ctx context.Context) ([]PrinterPlate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, plate, source, code, at, unit, side, unit_how FROM printer_plate`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PrinterPlate
	for rows.Next() {
		var p PrinterPlate
		var at string
		if err := rows.Scan(&p.PrinterID, &p.Plate, &p.Source, &p.Code, &at, &p.Unit, &p.Side, &p.UnitHow); err != nil {
			return nil, err
		}
		p.At, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, p)
	}
	return out, rows.Err()
}
