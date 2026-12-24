package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Where the amount a spool's count starts from (Spool.StartG) comes from.
const (
	SpoolFull    = "full"    // new when first seen: the weight in the chip
	SpoolPerson  = "person"  // a person said how much is on it
	SpoolGuess   = "guess"   // as SpoolFull, but an AMS measured much less: used before?
	SpoolPrinter = "printer" // what an AMS measured (spools used before the farm counted by spool)
)

// Spool is one spool with a chip that has an id of its own. The farm counts
// what the prints take from it, wherever it goes.
type Spool struct {
	UUID      string `json:"uuid"`
	Type      string `json:"type"`
	Name      string `json:"name"` // the maker's name, e.g. "PLA Matte"
	Color     string `json:"color"`
	ProfileID string `json:"profile_id,omitempty"`
	ProductID string `json:"product_id,omitempty"`
	WeightG   int    `json:"weight_g"` // net filament of a full spool, 0 = unknown
	// StartG is what was on it when the count began (-1 = not known yet),
	// BaseG what the farm's prints had taken from it by then.
	StartG    float64   `json:"start_g"`
	StartSrc  string    `json:"start_src"`
	BaseG     float64   `json:"-"`
	StartedAt time.Time `json:"started_at,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	// The slot it was seen in last.
	PrinterID string    `json:"printer_id,omitempty"`
	Unit      int       `json:"unit"`
	Slot      int       `json:"slot"`
	ExtID     int       `json:"ext_id,omitempty"`
	SeenAt    time.Time `json:"seen_at,omitzero"`
	// What an AMS measured last, -1 = never.
	PrinterG  int       `json:"printer_g"`
	PrinterAt time.Time `json:"printer_at,omitzero"`
	EmptiedAt time.Time `json:"emptied_at,omitzero"`
	Note      string    `json:"note,omitempty"`
}

// SpoolFeed is a part of a print fed from one spool: a filament of the file
// starts on one slot and goes on with the next spool when one runs out.
type SpoolFeed struct {
	JobID    int64     `json:"job_id"`
	Filament int       `json:"filament"`
	Seq      int       `json:"seq"`
	Unit     int       `json:"unit"`
	Slot     int       `json:"slot"`
	ExtID    int       `json:"ext_id,omitempty"`
	Spool    string    `json:"spool,omitempty"` // "" = a spool without a known chip
	FromPct  float64   `json:"from_pct"`
	At       time.Time `json:"at"`
	Grams    float64   `json:"grams"` // -1 until the print is over
}

// SpoolRunout is the end of a spool: the printer used it up, or a person took
// it out of use.
type SpoolRunout struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	PrinterID string    `json:"printer_id"`
	Unit      int       `json:"unit"`
	Slot      int       `json:"slot"`
	Spool     string    `json:"spool,omitempty"`
	Type      string    `json:"type"`
	Color     string    `json:"color"` // RRGGBB
	JobID     int64     `json:"job_id,omitempty"`
	// CountedG is what the farm had counted from the spool, StartG what was on
	// it when the count began (-1: not known, or a spool without a chip).
	CountedG float64 `json:"counted_g"`
	StartG   float64 `json:"start_g"`
	StartSrc string  `json:"start_src,omitempty"`
	// ByPerson: written off by a person, with OverG left on it (-1 = not said).
	ByPerson bool    `json:"by_person,omitempty"`
	OverG    float64 `json:"over_g"`
}

func tsOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

const spoolCols = `uuid, type, name, color, profile_id, product_id, weight_g, start_g, start_src, base_g, started_at,
	created_at, printer_id, unit, slot, ext_id, seen_at, printer_g, printer_at, emptied_at, note`

func scanSpool(scan func(...any) error) (*Spool, error) {
	var s Spool
	var started, created, seen, measured, emptied string
	if err := scan(&s.UUID, &s.Type, &s.Name, &s.Color, &s.ProfileID, &s.ProductID, &s.WeightG, &s.StartG, &s.StartSrc,
		&s.BaseG, &started, &created, &s.PrinterID, &s.Unit, &s.Slot, &s.ExtID, &seen, &s.PrinterG, &measured,
		&emptied, &s.Note); err != nil {
		return nil, err
	}
	s.StartedAt, s.CreatedAt, s.SeenAt = parseTS(started), parseTS(created), parseTS(seen)
	s.PrinterAt, s.EmptiedAt = parseTS(measured), parseTS(emptied)
	return &s, nil
}

// Spools lists the spools with a chip the farm has seen.
func (s *Store) Spools(ctx context.Context) ([]Spool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+spoolCols+` FROM spools ORDER BY created_at, uuid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Spool{}
	for rows.Next() {
		x, err := scanSpool(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// SpoolByID returns one spool, nil when the farm does not know it.
func (s *Store) SpoolByID(ctx context.Context, uuid string) (*Spool, error) {
	x, err := scanSpool(s.db.QueryRowContext(ctx, `SELECT `+spoolCols+` FROM spools WHERE uuid = ?`, uuid).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return x, err
}

// SaveSpool adds a spool or writes all of its fields.
func (s *Store) SaveSpool(ctx context.Context, x *Spool) error {
	if x.CreatedAt.IsZero() {
		x.CreatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO spools (`+spoolCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		x.UUID, x.Type, x.Name, x.Color, x.ProfileID, x.ProductID, x.WeightG, x.StartG, x.StartSrc, x.BaseG,
		tsOrEmpty(x.StartedAt), ts(x.CreatedAt), x.PrinterID, x.Unit, x.Slot, x.ExtID, tsOrEmpty(x.SeenAt), x.PrinterG,
		tsOrEmpty(x.PrinterAt), tsOrEmpty(x.EmptiedAt), x.Note)
	return err
}

// SpoolUse is what prints took from a spool.
type SpoolUse struct {
	SpoolFeed
	PrinterID string    `json:"printer_id"`
	Name      string    `json:"name"`
	Result    string    `json:"result"` // "" while it prints
	StartedAt time.Time `json:"started_at"`
	// EstG is the slicer's estimate of the whole filament of the print, ToPct
	// where the next spool took over (-1: it did not).
	EstG  float64 `json:"-"`
	ToPct float64 `json:"-"`
	Open  bool    `json:"open,omitempty"`
}

// SpoolUses lists the parts of prints fed from one spool ("": from every
// spool with a chip), newest first.
func (s *Store) SpoolUses(ctx context.Context, uuid string) ([]SpoolUse, error) {
	where, args := `f.spool != ''`, []any{}
	if uuid != "" {
		where, args = `f.spool = ?`, []any{uuid}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT f.job_id, f.filament, f.seq, f.unit, f.slot, f.ext_id, f.spool, f.from_pct,
		f.at, f.grams, j.printer_id, j.name, j.result, j.started_at, j.ended_at, COALESCE(p.est_g, 0),
		COALESCE((SELECT n.from_pct FROM spool_feeds n WHERE n.job_id = f.job_id AND n.filament = f.filament AND n.seq = f.seq + 1), -1)
		FROM spool_feeds f JOIN print_jobs j ON j.id = f.job_id
		LEFT JOIN job_filaments p ON p.job_id = f.job_id AND p.filament = f.filament
		WHERE `+where+` ORDER BY f.job_id DESC, f.seq DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpoolUse{}
	for rows.Next() {
		var u SpoolUse
		var at, started, ended string
		if err := rows.Scan(&u.JobID, &u.Filament, &u.Seq, &u.Unit, &u.Slot, &u.ExtID, &u.Spool, &u.FromPct, &at, &u.Grams,
			&u.PrinterID, &u.Name, &u.Result, &started, &ended, &u.EstG, &u.ToPct); err != nil {
			return nil, err
		}
		u.At, u.StartedAt, u.Open = parseTS(at), parseTS(started), ended == ""
		out = append(out, u)
	}
	return out, rows.Err()
}

// OpenFeeds returns what feeds each filament of the print a printer runs now.
func (s *Store) OpenFeeds(ctx context.Context, printerID string) ([]SpoolFeed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.job_id, f.filament, f.seq, f.unit, f.slot, f.ext_id, f.spool, f.from_pct, f.at, f.grams
		FROM spool_feeds f JOIN print_jobs j ON j.id = f.job_id
		WHERE j.printer_id = ? AND j.ended_at = '' AND
		f.seq = (SELECT MAX(n.seq) FROM spool_feeds n WHERE n.job_id = f.job_id AND n.filament = f.filament)
		ORDER BY f.filament`, printerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpoolFeed
	for rows.Next() {
		var f SpoolFeed
		var at string
		if err := rows.Scan(&f.JobID, &f.Filament, &f.Seq, &f.Unit, &f.Slot, &f.ExtID, &f.Spool, &f.FromPct, &at, &f.Grams); err != nil {
			return nil, err
		}
		f.At = parseTS(at)
		out = append(out, f)
	}
	return out, rows.Err()
}

// AddSpoolFeed records that a print goes on from another spool.
func (s *Store) AddSpoolFeed(ctx context.Context, f SpoolFeed) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO spool_feeds (job_id, filament, seq, unit, slot, ext_id, spool, from_pct, at, grams)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, -1)`, f.JobID, f.Filament, f.Seq, f.Unit, f.Slot, f.ExtID, f.Spool, f.FromPct, ts(f.At))
	return err
}

// MoveSpoolFeed corrects where in the print a spool took over.
func (s *Store) MoveSpoolFeed(ctx context.Context, f SpoolFeed, fromPct float64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE spool_feeds SET from_pct = ? WHERE job_id = ? AND filament = ? AND seq = ?`,
		fromPct, f.JobID, f.Filament, f.Seq)
	return err
}

// NameSpoolFeeds gives what was printed from a slot since a spool was put in
// it to the spool it turned out to be. Only parts booked to was ("" = to no
// spool) change.
func (s *Store) NameSpoolFeeds(ctx context.Context, printerID string, unit, slot, ext int, since time.Time, was, spool string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE spool_feeds SET spool = ? WHERE unit = ? AND slot = ? AND ext_id = ? AND at >= ?
		AND spool = ? AND job_id IN (SELECT id FROM print_jobs WHERE printer_id = ?)`, spool, unit, slot, ext, ts(since), was, printerID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AnyColor is the colour of a leftover nobody cares about: what is printed
// from it is not taken off the stock.
const AnyColor = "-"

// TellSpoolFeeds records what the parts of prints fed from a slot since a
// spool was put in it really were printed with.
func (s *Store) TellSpoolFeeds(ctx context.Context, printerID string, unit, slot, ext int, since time.Time, typ, color string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE spool_feeds SET type = ?, color = ? WHERE unit = ? AND slot = ? AND ext_id = ? AND at >= ?
		AND (type != ? OR color != ?) AND job_id IN (SELECT id FROM print_jobs WHERE printer_id = ?)`,
		typ, color, unit, slot, ext, ts(since), typ, color, printerID)
	return err
}

// bookFeeds splits what a filament of a print used over the spools it was fed
// from, by how far the print was at each change. Grams go evenly with the
// progress: the slicer does not say more.
func bookFeeds(ctx context.Context, tx *sql.Tx, jobID int64, f JobFilament, endProgress int) error {
	rows, err := tx.QueryContext(ctx, `SELECT seq, from_pct FROM spool_feeds WHERE job_id = ? AND filament = ? ORDER BY seq`, jobID, f.Filament)
	if err != nil {
		return err
	}
	var seq []int
	var from []float64
	for rows.Next() {
		var n int
		var p float64
		if err := rows.Scan(&n, &p); err != nil {
			rows.Close()
			return err
		}
		seq, from = append(seq, n), append(from, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	end := 100.0
	if f.UsedSource != UsedSlicer && endProgress >= 0 && endProgress < 100 {
		end = float64(endProgress)
	}
	for i, g := range splitFeeds(from, end, f.UsedG) {
		if _, err := tx.ExecContext(ctx, `UPDATE spool_feeds SET grams = ? WHERE job_id = ? AND filament = ? AND seq = ?`,
			g, jobID, f.Filament, seq[i]); err != nil {
			return err
		}
	}
	return nil
}

// splitFeeds shares grams over feeds starting at the given progress of a print
// that ended at end. Unknown grams (-1) stay unknown for all.
func splitFeeds(from []float64, end, grams float64) []float64 {
	out := make([]float64, len(from))
	for i := range out {
		switch {
		case grams < 0:
			out[i] = -1
		case end <= 0:
			if i == 0 {
				out[i] = grams
			}
		default:
			lo, hi := min(from[i], end), end
			if i == 0 {
				lo = 0
			}
			if i+1 < len(from) {
				hi = min(from[i+1], end)
			}
			out[i] = grams * max(hi-lo, 0) / end
		}
	}
	return out
}

const runoutCols = `id, at, printer_id, unit, slot, spool, type, color, job_id, counted_g, start_g, start_src, by_person, over_g`

// AddSpoolRunout records the end of a spool.
func (s *Store) AddSpoolRunout(ctx context.Context, r *SpoolRunout) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO spool_runouts (at, printer_id, unit, slot, spool, type, color, job_id, counted_g, start_g, start_src, by_person, over_g)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ts(r.At), r.PrinterID, r.Unit, r.Slot, r.Spool, r.Type, r.Color, r.JobID,
		r.CountedG, r.StartG, r.StartSrc, r.ByPerson, r.OverG)
	if err != nil {
		return err
	}
	r.ID, err = res.LastInsertId()
	return err
}

// SpoolRunouts lists the spools that ended, newest first.
func (s *Store) SpoolRunouts(ctx context.Context) ([]SpoolRunout, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+runoutCols+` FROM spool_runouts ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpoolRunout{}
	for rows.Next() {
		var r SpoolRunout
		var at string
		if err := rows.Scan(&r.ID, &at, &r.PrinterID, &r.Unit, &r.Slot, &r.Spool, &r.Type, &r.Color, &r.JobID,
			&r.CountedG, &r.StartG, &r.StartSrc, &r.ByPerson, &r.OverG); err != nil {
			return nil, err
		}
		r.At = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteSpoolRunout takes back a runout that was none.
func (s *Store) DeleteSpoolRunout(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM spool_runouts WHERE id = ?`, id)
	return err
}

// ChipHistory is one print of a spool with a chip as recorded before the farm
// counted by spool.
type ChipHistory struct {
	Spool, Type, Name, Color, ProfileID, ProductID, PrinterID string
	Unit, Slot, ExtID                                         int
	Start, End                                                time.Time
	StartG, StartPct, EndG, EndPct                            int
	UsedG                                                     float64
}

// ChipHistories lists the prints of spools with a chip, oldest first.
func (s *Store) ChipHistories(ctx context.Context) ([]ChipHistory, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.spool, f.loaded_type, f.loaded_brand, f.loaded_color, f.loaded_profile, f.loaded_product,
		j.printer_id, f.unit, f.slot, f.ext_id, j.started_at, j.ended_at, f.remain_start_g, f.remain_start_pct, f.remain_end_g,
		f.remain_end_pct, f.used_g, f.type
		FROM job_filaments f JOIN print_jobs j ON j.id = f.job_id WHERE f.spool != '' ORDER BY j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChipHistory
	for rows.Next() {
		var h ChipHistory
		var start, end, fileType string
		if err := rows.Scan(&h.Spool, &h.Type, &h.Name, &h.Color, &h.ProfileID, &h.ProductID, &h.PrinterID, &h.Unit, &h.Slot,
			&h.ExtID, &start, &end, &h.StartG, &h.StartPct, &h.EndG, &h.EndPct, &h.UsedG, &fileType); err != nil {
			return nil, err
		}
		h.Start, h.End = parseTS(start), parseTS(end)
		if h.Type == "" {
			h.Type = fileType
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
