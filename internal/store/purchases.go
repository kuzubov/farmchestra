package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Kinds of purchased items.
const (
	ItemFilament = "filament"
	ItemNozzle   = "nozzle"
	ItemPlate    = "plate" // build plate
	ItemPart     = "part"  // spare part or consumable of a printer (wiper, PTFE tube, grease)
	ItemOther    = "other"
)

// Purchase is one order: what was bought, when, where and for how much. A
// bundle has one price for everything in it; otherwise items may carry
// their own prices.
type Purchase struct {
	ID        int64          `json:"id"`
	BoughtOn  string         `json:"bought_on"` // YYYY-MM-DD
	Shop      string         `json:"shop"`
	URL       string         `json:"url"`
	Bundle    bool           `json:"bundle"`
	Price     float64        `json:"price"` // the whole order, 0 = not given
	Currency  string         `json:"currency"`
	Note      string         `json:"note"`
	CreatedAt time.Time      `json:"created_at"`
	Items     []PurchaseItem `json:"items"`
}

// PurchaseItem is one line of an order.
type PurchaseItem struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Brand    string `json:"brand"`
	Product  string `json:"product"` // e.g. "PLA Matte", "Textured PEI plate", "0.4 hardened nozzle"
	Material string `json:"material"`
	// Color is #RRGGBB of a filament, ColorName how the maker calls it.
	Color     string  `json:"color"`
	ColorName string  `json:"color_name"`
	Qty       int     `json:"qty"`
	UnitG     float64 `json:"unit_g"` // filament per spool, grams
	// Size: nozzle diameter, plate type or size, as the person writes it.
	Size         string  `json:"size"`
	PrinterModel string  `json:"printer_model"` // what it is for ("" = any)
	Price        float64 `json:"price"`         // the line, 0 = not given
	Note         string  `json:"note"`
	// Used: how many plates or nozzles were recorded from the line (Purchases).
	Used int `json:"used"`
}

// FilamentCount is how much filament of a material and colour a person found
// on the shelf at a time: the stock is counted on from it.
type FilamentCount struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Material  string    `json:"material"`
	Color     string    `json:"color"`
	ColorName string    `json:"color_name"`
	Grams     float64   `json:"grams"`
	Note      string    `json:"note"`
}

// Why filament was written off.
const (
	OffEmpty  = "empty"  // the spool is used up: the count was off
	OffThrown = "thrown" // thrown away or given away
)

// FilamentWriteOff is filament of a material and colour a person took off the
// stock. Grams below 0: more was used than the stock knew of.
type FilamentWriteOff struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Material  string    `json:"material"`
	Color     string    `json:"color"`
	ColorName string    `json:"color_name"`
	Grams     float64   `json:"grams"`
	Reason    string    `json:"reason"`
	Note      string    `json:"note"`
}

// ErrPurchaseNotFound is returned for an unknown purchase.
var ErrPurchaseNotFound = errors.New("purchase not found")

// SavePurchase adds an order (ID 0) or replaces one with its items.
func (s *Store) SavePurchase(ctx context.Context, p *Purchase) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old := map[int64]bool{} // the order's lines before
	if p.ID == 0 {
		if p.CreatedAt.IsZero() {
			p.CreatedAt = time.Now()
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO purchases (bought_on, shop, url, bundle, price, currency, note, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.BoughtOn, p.Shop, p.URL, p.Bundle, p.Price, p.Currency, p.Note, ts(p.CreatedAt))
		if err != nil {
			return err
		}
		if p.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE purchases SET bought_on = ?, shop = ?, url = ?, bundle = ?, price = ?, currency = ?, note = ?
			WHERE id = ?`, p.BoughtOn, p.Shop, p.URL, p.Bundle, p.Price, p.Currency, p.Note, p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrPurchaseNotFound
		}
		// The lines kept keep their ids: plates and nozzles point at them.
		rows, err := tx.QueryContext(ctx, `SELECT id FROM purchase_items WHERE purchase_id = ?`, p.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			old[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM purchase_items WHERE purchase_id = ?`, p.ID); err != nil {
			return err
		}
	}
	for i := range p.Items {
		it := &p.Items[i]
		var keep any // NULL = a new id
		if old[it.ID] {
			keep = it.ID
			delete(old, it.ID)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO purchase_items (id, purchase_id, kind, brand, product, material, color, color_name,
			qty, unit_g, size, printer_model, price, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			keep, p.ID, it.Kind, it.Brand, it.Product, it.Material, it.Color, it.ColorName, it.Qty, it.UnitG, it.Size, it.PrinterModel, it.Price, it.Note)
		if err != nil {
			return err
		}
		if it.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	for id := range old { // lines taken out of the order
		if err := unlinkPurchaseItem(ctx, tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PurchaseItemKind is the kind of a purchase line ("" = no such line).
func (s *Store) PurchaseItemKind(ctx context.Context, id int64) (string, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, `SELECT kind FROM purchase_items WHERE id = ?`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return kind, err
}

// unlinkPurchaseItem forgets a purchase line on the plates and nozzles that
// came from it (the line is gone).
func unlinkPurchaseItem(ctx context.Context, tx *sql.Tx, id int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE plate_units SET purchase_item_id = 0 WHERE purchase_item_id = ?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE nozzles SET purchase_item_id = 0 WHERE purchase_item_id = ?`, id)
	return err
}

// Purchases lists the orders with their items, newest first.
func (s *Store) Purchases(ctx context.Context) ([]Purchase, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, bought_on, shop, url, bundle, price, currency, note, created_at
		FROM purchases ORDER BY bought_on DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	out := []Purchase{}
	index := map[int64]int{}
	for rows.Next() {
		var p Purchase
		var created string
		if err := rows.Scan(&p.ID, &p.BoughtOn, &p.Shop, &p.URL, &p.Bundle, &p.Price, &p.Currency, &p.Note, &created); err != nil {
			rows.Close()
			return nil, err
		}
		p.CreatedAt = parseTS(created)
		p.Items = []PurchaseItem{}
		index[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	irows, err := s.db.QueryContext(ctx, `SELECT purchase_id, id, kind, brand, product, material, color, color_name, qty, unit_g,
		size, printer_model, price, note,
		(SELECT COUNT(*) FROM plate_units u WHERE u.purchase_item_id = purchase_items.id) +
		(SELECT COUNT(*) FROM nozzles n WHERE n.purchase_item_id = purchase_items.id)
		FROM purchase_items ORDER BY purchase_id, id`)
	if err != nil {
		return nil, err
	}
	defer irows.Close()
	for irows.Next() {
		var pid int64
		var it PurchaseItem
		if err := irows.Scan(&pid, &it.ID, &it.Kind, &it.Brand, &it.Product, &it.Material, &it.Color, &it.ColorName, &it.Qty,
			&it.UnitG, &it.Size, &it.PrinterModel, &it.Price, &it.Note, &it.Used); err != nil {
			return nil, err
		}
		if i, ok := index[pid]; ok {
			out[i].Items = append(out[i].Items, it)
		}
	}
	return out, irows.Err()
}

// DeletePurchase removes an order and its items.
func (s *Store) DeletePurchase(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE plate_units SET purchase_item_id = 0 WHERE purchase_item_id IN (SELECT id FROM purchase_items WHERE purchase_id = ?)`,
		`UPDATE nozzles SET purchase_item_id = 0 WHERE purchase_item_id IN (SELECT id FROM purchase_items WHERE purchase_id = ?)`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM purchases WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPurchaseNotFound
	}
	return tx.Commit()
}

// AddFilamentCount records a count of the filament on the shelf.
func (s *Store) AddFilamentCount(ctx context.Context, c *FilamentCount) error {
	if c.At.IsZero() {
		c.At = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO filament_counts (at, material, color, color_name, grams, note) VALUES (?, ?, ?, ?, ?, ?)`,
		ts(c.At), c.Material, c.Color, c.ColorName, c.Grams, c.Note)
	if err != nil {
		return err
	}
	c.ID, err = res.LastInsertId()
	return err
}

// FilamentCounts lists the counts, oldest first.
func (s *Store) FilamentCounts(ctx context.Context) ([]FilamentCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, material, color, color_name, grams, note FROM filament_counts ORDER BY at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FilamentCount{}
	for rows.Next() {
		var c FilamentCount
		var at string
		if err := rows.Scan(&c.ID, &at, &c.Material, &c.Color, &c.ColorName, &c.Grams, &c.Note); err != nil {
			return nil, err
		}
		c.At = parseTS(at)
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteFilamentCount removes a count made by mistake.
func (s *Store) DeleteFilamentCount(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM filament_counts WHERE id = ?`, id)
	return err
}

// AddFilamentWriteOff records filament taken off the stock.
func (s *Store) AddFilamentWriteOff(ctx context.Context, w *FilamentWriteOff) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO filament_writeoffs (at, material, color, color_name, grams, reason, note)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, ts(w.At), w.Material, w.Color, w.ColorName, w.Grams, w.Reason, w.Note)
	if err != nil {
		return err
	}
	w.ID, err = res.LastInsertId()
	return err
}

// FilamentWriteOffs lists what was written off, oldest first.
func (s *Store) FilamentWriteOffs(ctx context.Context) ([]FilamentWriteOff, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, material, color, color_name, grams, reason, note FROM filament_writeoffs ORDER BY at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FilamentWriteOff{}
	for rows.Next() {
		var w FilamentWriteOff
		var at string
		if err := rows.Scan(&w.ID, &at, &w.Material, &w.Color, &w.ColorName, &w.Grams, &w.Reason, &w.Note); err != nil {
			return nil, err
		}
		w.At = parseTS(at)
		out = append(out, w)
	}
	return out, rows.Err()
}

// DeleteFilamentWriteOff takes a write-off back.
func (s *Store) DeleteFilamentWriteOff(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM filament_writeoffs WHERE id = ?`, id)
	return err
}

// FilamentUse is the filament one print used of one kind for one filament of
// its file (a leftover nobody cares about has the colour "").
type FilamentUse struct {
	JobID    int64
	At       time.Time // when the print ended
	Material string    // as loaded, else as in the file
	Color    string    // #RRGGBB as loaded, else as in the file
	Brand    string    // sub brand of the spool, "" = unknown
	Grams    float64
	Leftover bool // not taken off the stock
}

// FilamentUses lists the filament used by the prints that ended, oldest
// first (prints without a known weight are left out).
func (s *Store) FilamentUses(ctx context.Context) ([]FilamentUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT j.id, j.ended_at,
		CASE WHEN p.type != '' THEN p.type WHEN f.loaded_type != '' THEN f.loaded_type ELSE f.type END,
		CASE WHEN p.color != '' THEN p.color WHEN f.loaded_color != '' THEN f.loaded_color ELSE f.color END,
		CASE WHEN p.color != '' THEN '' ELSE f.loaded_brand END, p.grams
		FROM job_filaments f JOIN print_jobs j ON j.id = f.job_id
		JOIN (SELECT job_id, filament, type, color, SUM(grams) AS grams FROM spool_feeds GROUP BY job_id, filament, type, color) p
			ON p.job_id = f.job_id AND p.filament = f.filament
		WHERE j.ended_at != '' AND f.used_g > 0 AND p.grams > 0 ORDER BY j.ended_at, j.id, f.filament, p.type, p.color`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FilamentUse{}
	for rows.Next() {
		var u FilamentUse
		var at string
		var color sql.NullString
		if err := rows.Scan(&u.JobID, &at, &u.Material, &color, &u.Brand, &u.Grams); err != nil {
			return nil, err
		}
		u.At, u.Color = parseTS(at), color.String
		if u.Leftover = u.Color == AnyColor; u.Leftover {
			u.Color = ""
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// FilamentPrinting lists the filament the prints running now take as the slicer
// planned it: it comes off the stock only when they end.
func (s *Store) FilamentPrinting(ctx context.Context) ([]FilamentUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT j.id,
		CASE WHEN f.loaded_type != '' THEN f.loaded_type ELSE f.type END,
		CASE WHEN f.loaded_color != '' THEN f.loaded_color ELSE f.color END, f.est_g
		FROM job_filaments f JOIN print_jobs j ON j.id = f.job_id
		WHERE j.ended_at = '' AND f.est_g > 0 ORDER BY j.id, f.filament`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FilamentUse{}
	for rows.Next() {
		var u FilamentUse
		if err := rows.Scan(&u.JobID, &u.Material, &u.Color, &u.Grams); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ReportJob is a print as the reports need it.
type ReportJob struct {
	ID        int64
	PrinterID string
	Start     time.Time
	End       time.Time // zero while it prints
	Result    string    // finished, failed, canceled ("" while it prints)
	Rejected  bool      // finished, but a person found it bad
	TaskID    int64
	Source    string // farm, direct
	// EndKnown: the end was seen, or worked out from the slicer's time; not
	// when it was only found later (then it is when it was found).
	EndKnown bool
	// A print of a series: the products on its plate and the good ones.
	Pieces, Good int
	Progress     int // where it ended, -1 = unknown
}

// ReportJobs lists the prints that ran at some time in [from, to).
func (s *Store) ReportJobs(ctx context.Context, from, to time.Time) ([]ReportJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, printer_id, started_at, ended_at, result, rejected_at != '', task_id, source,
		end_unseen = 0 OR end_estimated = 1, pieces, good, end_progress
		FROM print_jobs WHERE started_at < ? AND (ended_at = '' OR ended_at >= ?) ORDER BY started_at, id`, ts(to), ts(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportJob{}
	for rows.Next() {
		var j ReportJob
		var a, b string
		if err := rows.Scan(&j.ID, &j.PrinterID, &a, &b, &j.Result, &j.Rejected, &j.TaskID, &j.Source, &j.EndKnown,
			&j.Pieces, &j.Good, &j.Progress); err != nil {
			return nil, err
		}
		j.Start, j.End = parseTS(a), parseTS(b)
		out = append(out, j)
	}
	return out, rows.Err()
}

// TasksDone counts the queue tasks finished in [from, to).
func (s *Store) TasksDone(ctx context.Context, from, to time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE status = 'done' AND done_at >= ? AND done_at < ?`,
		ts(from), ts(to)).Scan(&n)
	return n, err
}

// CostJob is an ended print for the cost report.
type CostJob struct {
	ID          int64
	PrinterID   string
	Name        string
	Start, End  time.Time
	Result      string // finished, failed, canceled, unknown
	Rejected    bool
	ProjectID   int64
	ProjectPath string // file printed inside the project folder, "" = unknown
	ProjectName string // also of a deleted project
	ProjectGone bool   // the project was deleted
	Category    string // the project's category name, "" = none
	OneOff      bool   // a one-off order
	PhotoID     int64  // the end-of-print photo, 0 = none
	Plate       int    // plate of the project file printed, 0 = unknown
	PlateName   string
	Only        bool    // printed only some things of the plate again
	BadShare    float64 // part of the material in things found bad, 0 = none
	// A print of a series: the products on its plate and the good ones, and of
	// a mixed one those of every kind.
	Pieces, Good int
	Kinds        []JobKind
	Progress     int // where it ended, -1 = unknown
}

// ProjectInfo is a product as the reports show it, also a deleted one.
type ProjectInfo struct {
	Name, Category string
	Gone, OneOff   bool
}

// ProjectInfos are the products there are and were.
func (s *Store) ProjectInfos(ctx context.Context) (map[int64]ProjectInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, COALESCE(c.name, ''), 0, p.kind = 'one_off'
		FROM projects p LEFT JOIN categories c ON c.id = p.category_id
		UNION ALL SELECT project_id, name, category, 1, kind = 'one_off' FROM deleted_projects
		WHERE project_id NOT IN (SELECT id FROM projects)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]ProjectInfo{}
	for rows.Next() {
		var id int64
		var p ProjectInfo
		if err := rows.Scan(&id, &p.Name, &p.Category, &p.Gone, &p.OneOff); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// CostJobs lists the prints that ended in [from, to), oldest first.
func (s *Store) CostJobs(ctx context.Context, from, to time.Time) ([]CostJob, error) {
	kinds, err := s.kindReader(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT j.id, j.printer_id, j.name, j.started_at, j.ended_at, j.result,
		j.rejected_at != '', j.project_id, j.project_path,
		COALESCE(p.name, d.name, ''), j.project_id > 0 AND p.id IS NULL,
		COALESCE(c.name, d.category, ''), COALESCE(p.kind, d.kind, '') = 'one_off',
		COALESCE((SELECT MIN(m.id) FROM media m WHERE m.job_id = j.id AND m.kind = 'photo'), 0), j.plate, j.plate_name,
		j.pieces, j.good, j.end_progress, j.kinds, j.task_id, j.task_plate > 1000,
		COALESCE((SELECT SUM(b.share) FROM bad_parts b WHERE b.job_id = j.id), 0)
		FROM print_jobs j
		LEFT JOIN projects p ON p.id = j.project_id
		LEFT JOIN deleted_projects d ON d.project_id = j.project_id
		LEFT JOIN categories c ON c.id = p.category_id
		WHERE j.ended_at != '' AND j.ended_at >= ? AND j.ended_at < ? ORDER BY j.ended_at, j.id`, ts(from), ts(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CostJob{}
	for rows.Next() {
		var j CostJob
		var a, b, kindText string
		var task int64
		if err := rows.Scan(&j.ID, &j.PrinterID, &j.Name, &a, &b, &j.Result, &j.Rejected, &j.ProjectID, &j.ProjectPath,
			&j.ProjectName, &j.ProjectGone, &j.Category, &j.OneOff, &j.PhotoID, &j.Plate, &j.PlateName,
			&j.Pieces, &j.Good, &j.Progress, &kindText, &task, &j.Only, &j.BadShare); err != nil {
			return nil, err
		}
		j.Kinds = kinds.read(kindText, task)
		j.Start, j.End = parseTS(a), parseTS(b)
		out = append(out, j)
	}
	return out, rows.Err()
}

// FirstJobStart is the start of the oldest print the farm knows (zero: none).
func (s *Store) FirstJobStart(ctx context.Context) (time.Time, error) {
	var a sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(started_at) FROM print_jobs WHERE started_at != ''`).Scan(&a); err != nil {
		return time.Time{}, err
	}
	return parseTS(a.String), nil
}
