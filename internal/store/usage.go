package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Where a used amount of filament comes from.
const (
	UsedPrinter       = "printer"        // the printer reported the length it fed
	UsedSlicer        = "slicer"         // the slicer's estimate (printer reports nothing)
	UsedSlicerPartial = "slicer_partial" // estimate times the progress of a stopped print
)

// JobPlan is what the slicer expects of a print the farm sent.
type JobPlan struct {
	Model    string `json:"model"`
	EstTimeS int    `json:"est_time_s"`
	// EstChanges is how often the print switches filament.
	EstChanges int           `json:"est_changes"`
	Filaments  []JobFilament `json:"filaments"`
	// Plate is the plate of the slicer project printed (0 = unknown) and
	// PlateName the name it has in the slicer ("" = none).
	Plate     int    `json:"plate"`
	PlateName string `json:"plate_name,omitempty"`
	// How the print was sliced: slicer, presets, layer height, the plate type
	// it was sliced for (slicer's name) and the build plate on the printer
	// (type id of package plates).
	Slicer        string  `json:"slicer,omitempty"`
	MachinePreset string  `json:"machine_preset,omitempty"`
	ProcessPreset string  `json:"process_preset,omitempty"`
	LayerHeight   float64 `json:"layer_height,omitempty"`
	SliceBed      string  `json:"slice_bed,omitempty"`
	BuildPlate    string  `json:"build_plate,omitempty"`
	// PlateUnit is the build plate itself (plate_units id) and PlateSide its
	// side up; 0 = not known.
	PlateUnit int64 `json:"plate_unit,omitempty"`
	PlateSide int   `json:"plate_side,omitempty"`
}

// JobFilament is one filament of a print: the estimate, the slot it was fed
// from and, after the print, how much was used.
type JobFilament struct {
	Filament int     `json:"filament"` // number in the file, 1-based
	Type     string  `json:"type"`
	Color    string  `json:"color"`
	EstG     float64 `json:"est_g"`
	EstM     float64 `json:"est_m"`
	// The slot: AMS unit (-1 external spool, -2 unknown), slot, external holder id.
	Unit     int    `json:"unit"`
	Slot     int    `json:"slot"`
	ExtID    int    `json:"ext_id,omitempty"`
	Extruder int    `json:"extruder"` // printer extruder, -1 unknown
	Spool    string `json:"spool,omitempty"`
	// LoadedType and LoadedColor are what the printer reported in the slot at
	// the start: the filament really printed with (Type and Color are the
	// file's, which may differ under the colour rule "manual").
	LoadedType  string `json:"loaded_type,omitempty"`
	LoadedColor string `json:"loaded_color,omitempty"`
	// The spool's sub brand (e.g. "PLA Glow"), slicer profile id and product
	// code, as the printer reported them.
	LoadedBrand   string `json:"loaded_brand,omitempty"`
	LoadedProfile string `json:"loaded_profile,omitempty"`
	LoadedProduct string `json:"loaded_product,omitempty"`
	// Preset is the slicer's filament preset the print was sliced with.
	Preset string `json:"preset,omitempty"`
	// The nozzle the filament went through.
	NozzleDiameter float64 `json:"nozzle_diameter,omitempty"`
	NozzleType     string  `json:"nozzle_type,omitempty"`
	// What the spool held at the start and the end of the print, as the
	// printer estimated it (-1 = unknown).
	RemainStartG   int `json:"remain_start_g"`
	RemainStartPct int `json:"remain_start_pct"`
	RemainEndG     int `json:"remain_end_g"`
	RemainEndPct   int `json:"remain_end_pct"`
	// Used after the print, -1 while unknown; UsedSource says where it comes from.
	UsedG      float64 `json:"used_g"`
	UsedM      float64 `json:"used_m"`
	UsedSource string  `json:"used_source,omitempty"`
}

// FeedFrom sets the slot a filament is fed from and what the printer reports
// in it at the start of the print.
func (f *JobFilament) FeedFrom(t printer.Tray) {
	f.Unit, f.Slot, f.ExtID = t.Unit, t.Slot, t.ExtID
	f.Extruder, f.Spool = t.Extruder, t.SpoolUUID
	f.LoadedType, f.LoadedColor = t.Type, strings.ToUpper(t.Color)
	f.LoadedBrand, f.LoadedProfile, f.LoadedProduct = t.Brand, t.ProfileID, t.ProductID
	f.RemainStartG, f.RemainStartPct = TrayRemain(t)
}

// JobUsage is the estimate and the outcome of one print.
type JobUsage struct {
	JobID         int64     `json:"job_id"`
	PrinterID     string    `json:"printer_id"`
	Model         string    `json:"model"`
	Result        string    `json:"result"`
	Source        string    `json:"source"` // farm or direct (see Job.Source)
	StartedAt     time.Time `json:"started_at"`
	EndedAt       time.Time `json:"ended_at,omitzero"`
	EstTimeS      int       `json:"est_time_s"`
	EstChanges    int       `json:"est_changes"`
	Plate         int       `json:"plate"`
	PlateName     string    `json:"plate_name,omitempty"`
	Slicer        string    `json:"slicer,omitempty"`
	MachinePreset string    `json:"machine_preset,omitempty"`
	ProcessPreset string    `json:"process_preset,omitempty"`
	LayerHeight   float64   `json:"layer_height,omitempty"`
	SliceBed      string    `json:"slice_bed,omitempty"`
	BuildPlate    string    `json:"build_plate,omitempty"`
	PlateUnit     int64     `json:"plate_unit,omitempty"`
	PlateSide     int       `json:"plate_side,omitempty"`
	// PrinterTimeS is the print time the printer reported (0 = not reported).
	PrinterTimeS int `json:"printer_time_s"`
	// PrinterUsedM is the filament length the printer reported (-1 = not reported).
	PrinterUsedM float64       `json:"printer_used_m"`
	EndProgress  int           `json:"end_progress"`
	Filaments    []JobFilament `json:"filaments"`
}

// TrayRemain is what a slot holds as the printer estimates it: grams (spools
// with a tag only) and percent; -1 when unknown.
func TrayRemain(t printer.Tray) (g, pct int) {
	g, pct = -1, t.RemainPct
	if t.RFID && t.RemainG >= 0 {
		g = t.RemainG
	}
	if t.Empty || pct < 0 {
		pct = -1
	}
	return g, pct
}

// SetJobBuildPlate records the build plate a print is on: its type, the plate
// itself and its side (0 = not known). A plate read or set while it prints is
// the one under it.
func (s *Store) SetJobBuildPlate(ctx context.Context, jobID int64, plate string, unit int64, side int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET build_plate = ?, plate_unit = ?, plate_side = ? WHERE id = ?`,
		plate, unit, side, jobID)
	return err
}

// SetJobPlan stores the model and the slicer's estimate of a print.
func (s *Store) SetJobPlan(ctx context.Context, jobID int64, p JobPlan) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET model = ?, est_time_s = ?, est_changes = ?, plate = ?, plate_name = ?,
		slicer = ?, machine_preset = ?, process_preset = ?, layer_height = ?, slice_bed = ?, build_plate = ?,
		plate_unit = ?, plate_side = ? WHERE id = ?`, p.Model, p.EstTimeS, p.EstChanges, p.Plate, p.PlateName,
		p.Slicer, p.MachinePreset, p.ProcessPreset, p.LayerHeight, p.SliceBed, p.BuildPlate, p.PlateUnit, p.PlateSide, jobID); err != nil {
		return err
	}
	for _, t := range []string{"job_filaments", "spool_feeds"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE job_id = ?`, jobID); err != nil {
			return err
		}
	}
	for _, f := range p.Filaments {
		if _, err := tx.ExecContext(ctx, `INSERT INTO job_filaments (job_id, filament, type, color, est_g, est_m,
			unit, slot, ext_id, extruder, spool, loaded_type, loaded_color, loaded_brand, loaded_profile, loaded_product,
			preset, nozzle_diameter, nozzle_type, remain_start_g, remain_start_pct)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			jobID, f.Filament, f.Type, f.Color, f.EstG, f.EstM, f.Unit, f.Slot, f.ExtID, f.Extruder, f.Spool,
			f.LoadedType, f.LoadedColor, f.LoadedBrand, f.LoadedProfile, f.LoadedProduct,
			f.Preset, f.NozzleDiameter, f.NozzleType, f.RemainStartG, f.RemainStartPct); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO spool_feeds (job_id, filament, seq, unit, slot, ext_id, spool, from_pct, at, grams)
			SELECT id, ?, 0, ?, ?, ?, ?, 0, started_at, -1 FROM print_jobs WHERE id = ?`,
			f.Filament, f.Unit, f.Slot, f.ExtID, f.Spool, jobID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetJobEstimate stores what the print file of a job says, for a print the farm
// did not send, whose file is read after the start. The build plate stays.
func (s *Store) SetJobEstimate(ctx context.Context, jobID int64, p JobPlan) error {
	u, err := s.JobUsageOf(ctx, jobID)
	if err != nil {
		return err
	}
	if u == nil {
		return sql.ErrNoRows
	}
	p.Model, p.BuildPlate, p.PlateUnit, p.PlateSide = u.Model, u.BuildPlate, u.PlateUnit, u.PlateSide
	return s.SetJobPlan(ctx, jobID, p)
}

// SetJobOutcome stores what the printer reported at the end of a print and
// the filament used per filament of the file.
func (s *Store) SetJobOutcome(ctx context.Context, jobID int64, printerTimeS int, printerUsedM float64,
	endProgress int, used []JobFilament) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET printer_time_s = ?, printer_used_m = ?, end_progress = ?
		WHERE id = ?`, printerTimeS, printerUsedM, endProgress, jobID); err != nil {
		return err
	}
	for _, f := range used {
		if _, err := tx.ExecContext(ctx, `UPDATE job_filaments SET used_g = ?, used_m = ?, used_source = ?, remain_end_g = ?, remain_end_pct = ?
			WHERE job_id = ? AND filament = ?`, f.UsedG, f.UsedM, f.UsedSource, f.RemainEndG, f.RemainEndPct, jobID, f.Filament); err != nil {
			return err
		}
		if err := bookFeeds(ctx, tx, jobID, f, endProgress); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// JobUsageOf returns the estimate and the outcome of one print.
func (s *Store) JobUsageOf(ctx context.Context, jobID int64) (*JobUsage, error) {
	list, err := s.jobUsages(ctx, `id = ?`, jobID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// JobUsages returns the usage of the prints ended since a time, newest first.
func (s *Store) JobUsages(ctx context.Context, printerID string, limit int) ([]JobUsage, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if printerID != "" {
		return s.jobUsages(ctx, `printer_id = ? ORDER BY id DESC LIMIT ?`, printerID, limit)
	}
	return s.jobUsages(ctx, `1 ORDER BY id DESC LIMIT ?`, limit)
}

func (s *Store) jobUsages(ctx context.Context, where string, args ...any) ([]JobUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, printer_id, model, result, source, started_at, ended_at, est_time_s,
		est_changes, plate, plate_name, slicer, machine_preset, process_preset, layer_height, slice_bed, build_plate, plate_unit, plate_side, printer_time_s, printer_used_m, end_progress FROM print_jobs WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	var out []JobUsage
	index := map[int64]int{}
	for rows.Next() {
		var u JobUsage
		var started, ended string
		if err := rows.Scan(&u.JobID, &u.PrinterID, &u.Model, &u.Result, &u.Source, &started, &ended, &u.EstTimeS,
			&u.EstChanges, &u.Plate, &u.PlateName, &u.Slicer, &u.MachinePreset, &u.ProcessPreset, &u.LayerHeight,
			&u.SliceBed, &u.BuildPlate, &u.PlateUnit, &u.PlateSide, &u.PrinterTimeS, &u.PrinterUsedM, &u.EndProgress); err != nil {
			rows.Close()
			return nil, err
		}
		u.StartedAt, u.EndedAt = parseTS(started), parseTS(ended)
		u.Filaments = []JobFilament{}
		index[u.JobID] = len(out)
		out = append(out, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	frows, err := s.db.QueryContext(ctx, `SELECT job_id, filament, type, color, est_g, est_m, unit, slot, ext_id,
		extruder, spool, loaded_type, loaded_color, loaded_brand, loaded_profile, loaded_product, preset,
		nozzle_diameter, nozzle_type, remain_start_g, remain_start_pct, remain_end_g, remain_end_pct, used_g, used_m, used_source FROM job_filaments ORDER BY job_id, filament`)
	if err != nil {
		return nil, err
	}
	defer frows.Close()
	for frows.Next() {
		var id int64
		var f JobFilament
		if err := frows.Scan(&id, &f.Filament, &f.Type, &f.Color, &f.EstG, &f.EstM, &f.Unit, &f.Slot, &f.ExtID,
			&f.Extruder, &f.Spool, &f.LoadedType, &f.LoadedColor, &f.LoadedBrand, &f.LoadedProfile, &f.LoadedProduct,
			&f.Preset, &f.NozzleDiameter, &f.NozzleType, &f.RemainStartG, &f.RemainStartPct, &f.RemainEndG, &f.RemainEndPct,
			&f.UsedG, &f.UsedM, &f.UsedSource); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			out[i].Filaments = append(out[i].Filaments, f)
		}
	}
	return out, frows.Err()
}

// PrinterUsage is the work of one printer over all recorded prints.
type PrinterUsage struct {
	PrinterID string  `json:"printer_id"`
	Prints    int     `json:"prints"`
	Direct    int     `json:"direct"`  // prints started past the farm (at the printer or from a slicer)
	PrintS    int64   `json:"print_s"` // wall time from start to end of the prints
	UsedG     float64 `json:"used_g"`  // filament through the head, where known
	// Slots is the filament fed through every slot.
	Slots []SlotUsage `json:"slots"`
}

// SlotUsage is the filament fed through one slot of a printer.
type SlotUsage struct {
	Unit  int     `json:"unit"`
	Slot  int     `json:"slot"`
	ExtID int     `json:"ext_id,omitempty"`
	UsedG float64 `json:"used_g"`
	UsedM float64 `json:"used_m"`
}

// PrinterUsages sums up the ended prints of every printer.
func (s *Store) PrinterUsages(ctx context.Context) ([]PrinterUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, source, started_at, ended_at FROM print_jobs WHERE ended_at != ''`)
	if err != nil {
		return nil, err
	}
	by := map[string]*PrinterUsage{}
	var order []string
	get := func(id string) *PrinterUsage {
		if by[id] == nil {
			by[id] = &PrinterUsage{PrinterID: id, Slots: []SlotUsage{}}
			order = append(order, id)
		}
		return by[id]
	}
	for rows.Next() {
		var id, source, started, ended string
		if err := rows.Scan(&id, &source, &started, &ended); err != nil {
			rows.Close()
			return nil, err
		}
		u := get(id)
		u.Prints++
		if source == SourceDirect {
			u.Direct++
		}
		if a, b := parseTS(started), parseTS(ended); !a.IsZero() && b.After(a) {
			u.PrintS += int64(b.Sub(a).Seconds())
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	frows, err := s.db.QueryContext(ctx, `SELECT j.printer_id, f.unit, f.slot, f.ext_id, SUM(f.used_g), SUM(f.used_m)
		FROM job_filaments f JOIN print_jobs j ON j.id = f.job_id WHERE f.used_g >= 0
		GROUP BY j.printer_id, f.unit, f.slot, f.ext_id ORDER BY j.printer_id, f.unit, f.slot`)
	if err != nil {
		return nil, err
	}
	defer frows.Close()
	for frows.Next() {
		var id string
		var su SlotUsage
		if err := frows.Scan(&id, &su.Unit, &su.Slot, &su.ExtID, &su.UsedG, &su.UsedM); err != nil {
			return nil, err
		}
		u := get(id)
		u.UsedG += su.UsedG
		if su.Unit != -2 {
			u.Slots = append(u.Slots, su)
		}
	}
	out := make([]PrinterUsage, 0, len(order))
	for _, id := range order {
		out = append(out, *by[id])
	}
	return out, frows.Err()
}
