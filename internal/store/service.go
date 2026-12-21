package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ServiceJob is a piece of printer service the owner names: oil the rails,
// clean the fans, check the belts... It is due again after EveryH hours of
// printing, EveryKg kg of filament or EveryDays days (each 0 = not counted),
// whichever comes first. Deadlines are soft: a due job is shown, it never
// stops the printer by itself.
type ServiceJob struct {
	ID        int64     `json:"id"`
	PrinterID string    `json:"printer_id"`
	Name      string    `json:"name"`
	Note      string    `json:"note,omitempty"`
	EveryH    float64   `json:"every_h"`
	EveryKg   float64   `json:"every_kg"`
	EveryDays float64   `json:"every_days"`
	Since     time.Time `json:"since"` // counted from here when it was never done
	CreatedAt time.Time `json:"created_at"`
	// Work since it was last done (or since Since).
	From   time.Time `json:"from"`
	Prints int       `json:"prints"`
	PrintS int64     `json:"print_s"`
	UsedG  float64   `json:"used_g"`
	Days   float64   `json:"days"`
	// Due is the share of the interval used up (the largest of the counted
	// ones): 1 = due now, more = late. 0 when no interval is set.
	Due float64 `json:"due"`
	// Done are the latest records of the job, newest first.
	Done []ServiceDone `json:"done"`
	// OrderID is the open service order holding the job (0 = none).
	OrderID int64 `json:"order_id,omitempty"`
}

// ServiceDone records a service job done.
type ServiceDone struct {
	ID      int64     `json:"id"`
	JobID   int64     `json:"job_id"`
	DoneAt  time.Time `json:"done_at"`
	Note    string    `json:"note,omitempty"`
	OrderID int64     `json:"order_id,omitempty"`
}

// Kinds of ServiceItem.
const (
	ServiceItemJob  = "job"  // a ServiceJob to do
	ServiceItemPart = "part" // a Consumable to replace
)

// ServiceOrder is a service of one printer the manager gives the operator
// for a day. From that day until it is finished the printer takes no new
// print from the farm.
type ServiceOrder struct {
	ID         int64         `json:"id"`
	PrinterID  string        `json:"printer_id"`
	Day        string        `json:"day"` // YYYY-MM-DD, local time
	Note       string        `json:"note,omitempty"`
	CreatedAt  time.Time     `json:"created_at"`
	FinishedAt time.Time     `json:"finished_at,omitzero"`
	Items      []ServiceItem `json:"items"`
}

// ServiceItem is one thing to do in a service order.
type ServiceItem struct {
	ID      int64     `json:"id"`
	OrderID int64     `json:"order_id"`
	Kind    string    `json:"kind"`
	RefID   int64     `json:"ref_id"`
	Name    string    `json:"name"`
	DoneAt  time.Time `json:"done_at,omitzero"`
}

// Errors of the service records.
var (
	ErrOrderClosed = errors.New("the service is finished already")
	ErrNoItems     = errors.New("a service needs at least one job or part")
)

const serviceJobCols = `id, printer_id, name, note, every_h, every_kg, every_days, since, created_at`

// ServiceJobs lists the service jobs of a printer ("" = all printers) with
// the work done since each was last done.
func (s *Store) ServiceJobs(ctx context.Context, printerID string) ([]ServiceJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+serviceJobCols+` FROM service_jobs
		WHERE ? = '' OR printer_id = ? ORDER BY printer_id, name COLLATE NOCASE, id`, printerID, printerID)
	if err != nil {
		return nil, err
	}
	out := []ServiceJob{}
	for rows.Next() {
		var j ServiceJob
		var since, created string
		if err := rows.Scan(&j.ID, &j.PrinterID, &j.Name, &j.Note, &j.EveryH, &j.EveryKg, &j.EveryDays, &since, &created); err != nil {
			rows.Close()
			return nil, err
		}
		j.Since, j.CreatedAt = parseTS(since), parseTS(created)
		j.Done = []ServiceDone{}
		out = append(out, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	open, err := s.openServiceJobs(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range out {
		j := &out[i]
		if j.Done, err = s.serviceDone(ctx, j.ID, 10); err != nil {
			return nil, err
		}
		j.From = j.Since
		if len(j.Done) > 0 && j.Done[0].DoneAt.After(j.From) {
			j.From = j.Done[0].DoneAt
		}
		if j.Prints, j.PrintS, j.UsedG, err = s.printerWork(ctx, j.PrinterID, false, 0, 0, j.From, now.Add(time.Hour)); err != nil {
			return nil, err
		}
		j.Days = now.Sub(j.From).Hours() / 24
		j.Due = serviceDue(*j)
		j.OrderID = open[j.ID]
	}
	return out, nil
}

// serviceDue is the share of the job's interval used up.
func serviceDue(j ServiceJob) float64 {
	due := 0.0
	if j.EveryH > 0 {
		due = max(due, float64(j.PrintS)/3600/j.EveryH)
	}
	if j.EveryKg > 0 {
		due = max(due, j.UsedG/1000/j.EveryKg)
	}
	if j.EveryDays > 0 {
		due = max(due, j.Days/j.EveryDays)
	}
	return due
}

// openServiceJobs maps the jobs in open service orders to their order.
func (s *Store) openServiceJobs(ctx context.Context) (map[int64]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.ref_id, o.id FROM service_items i JOIN service_orders o ON o.id = i.order_id
		WHERE o.finished_at = '' AND i.kind = ?`, ServiceItemJob)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var job, order int64
		if err := rows.Scan(&job, &order); err != nil {
			return nil, err
		}
		out[job] = order
	}
	return out, rows.Err()
}

func (s *Store) serviceDone(ctx context.Context, jobID int64, limit int) ([]ServiceDone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, job_id, done_at, note, order_id FROM service_done WHERE job_id = ?
		ORDER BY done_at DESC, id DESC LIMIT ?`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServiceDone{}
	for rows.Next() {
		var d ServiceDone
		var at string
		if err := rows.Scan(&d.ID, &d.JobID, &at, &d.Note, &d.OrderID); err != nil {
			return nil, err
		}
		d.DoneAt = parseTS(at)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ServiceJob is one job with its work (nil when there is none).
func (s *Store) ServiceJob(ctx context.Context, id int64) (*ServiceJob, error) {
	var printerID string
	err := s.db.QueryRowContext(ctx, `SELECT printer_id FROM service_jobs WHERE id = ?`, id).Scan(&printerID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := s.ServiceJobs(ctx, printerID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, nil
}

// AddServiceJob records a new service job of a printer.
func (s *Store) AddServiceJob(ctx context.Context, j *ServiceJob) error {
	j.CreatedAt = time.Now()
	if j.Since.IsZero() {
		j.Since = j.CreatedAt
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO service_jobs (printer_id, name, note, every_h, every_kg, every_days, since, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, j.PrinterID, j.Name, j.Note, j.EveryH, j.EveryKg, j.EveryDays, ts(j.Since), ts(j.CreatedAt))
	if err != nil {
		return err
	}
	j.ID, err = res.LastInsertId()
	return err
}

// UpdateServiceJob changes the name, note and intervals of a job.
func (s *Store) UpdateServiceJob(ctx context.Context, j ServiceJob) error {
	return affected(s.db.ExecContext(ctx, `UPDATE service_jobs SET name = ?, note = ?, every_h = ?, every_kg = ?, every_days = ?
		WHERE id = ?`, j.Name, j.Note, j.EveryH, j.EveryKg, j.EveryDays, j.ID))
}

// DeleteServiceJob forgets a job and its records.
func (s *Store) DeleteServiceJob(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM service_jobs WHERE id = ?`, id))
}

// MarkServiceDone records a job done at a time.
func (s *Store) MarkServiceDone(ctx context.Context, d *ServiceDone) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO service_done (job_id, done_at, note, order_id)
		SELECT id, ?, ?, ? FROM service_jobs WHERE id = ?`, ts(d.DoneAt), d.Note, d.OrderID, d.JobID)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	d.ID, err = res.LastInsertId()
	return err
}

// DeleteServiceDone forgets a record of a job done (made by mistake).
func (s *Store) DeleteServiceDone(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM service_done WHERE id = ?`, id))
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ServiceOrders lists the open service orders and the ones finished since a
// time, the earliest day first.
func (s *Store) ServiceOrders(ctx context.Context, finishedSince time.Time) ([]ServiceOrder, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, printer_id, day, note, created_at, finished_at FROM service_orders
		WHERE finished_at = '' OR finished_at >= ? ORDER BY finished_at != '', day, printer_id, id`, ts(finishedSince))
	if err != nil {
		return nil, err
	}
	out := []ServiceOrder{}
	idx := map[int64]int{}
	for rows.Next() {
		var o ServiceOrder
		var created, finished string
		if err := rows.Scan(&o.ID, &o.PrinterID, &o.Day, &o.Note, &created, &finished); err != nil {
			rows.Close()
			return nil, err
		}
		o.CreatedAt, o.FinishedAt = parseTS(created), parseTS(finished)
		o.Items = []ServiceItem{}
		idx[o.ID] = len(out)
		out = append(out, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	items, err := s.db.QueryContext(ctx, `SELECT i.id, i.order_id, i.kind, i.ref_id, i.name, i.done_at FROM service_items i
		JOIN service_orders o ON o.id = i.order_id WHERE o.finished_at = '' OR o.finished_at >= ? ORDER BY i.id`, ts(finishedSince))
	if err != nil {
		return nil, err
	}
	defer items.Close()
	for items.Next() {
		var it ServiceItem
		var done string
		if err := items.Scan(&it.ID, &it.OrderID, &it.Kind, &it.RefID, &it.Name, &done); err != nil {
			return nil, err
		}
		it.DoneAt = parseTS(done)
		if i, ok := idx[it.OrderID]; ok {
			out[i].Items = append(out[i].Items, it)
		}
	}
	return out, items.Err()
}

// ServiceOrder is one order with its items (nil when there is none).
func (s *Store) ServiceOrder(ctx context.Context, id int64) (*ServiceOrder, error) {
	var o ServiceOrder
	var created, finished string
	err := s.db.QueryRowContext(ctx, `SELECT id, printer_id, day, note, created_at, finished_at FROM service_orders WHERE id = ?`, id).
		Scan(&o.ID, &o.PrinterID, &o.Day, &o.Note, &created, &finished)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	o.CreatedAt, o.FinishedAt = parseTS(created), parseTS(finished)
	rows, err := s.db.QueryContext(ctx, `SELECT id, order_id, kind, ref_id, name, done_at FROM service_items WHERE order_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	o.Items = []ServiceItem{}
	for rows.Next() {
		var it ServiceItem
		var done string
		if err := rows.Scan(&it.ID, &it.OrderID, &it.Kind, &it.RefID, &it.Name, &done); err != nil {
			return nil, err
		}
		it.DoneAt = parseTS(done)
		o.Items = append(o.Items, it)
	}
	return &o, rows.Err()
}

// AddServiceOrder records a service of a printer for a day.
func (s *Store) AddServiceOrder(ctx context.Context, o *ServiceOrder) error {
	if len(o.Items) == 0 {
		return ErrNoItems
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	o.CreatedAt = time.Now()
	res, err := tx.ExecContext(ctx, `INSERT INTO service_orders (printer_id, day, note, created_at) VALUES (?, ?, ?, ?)`,
		o.PrinterID, o.Day, o.Note, ts(o.CreatedAt))
	if err != nil {
		return err
	}
	if o.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for i := range o.Items {
		it := &o.Items[i]
		it.OrderID = o.ID
		res, err := tx.ExecContext(ctx, `INSERT INTO service_items (order_id, kind, ref_id, name) VALUES (?, ?, ?, ?)`,
			o.ID, it.Kind, it.RefID, it.Name)
		if err != nil {
			return err
		}
		if it.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetServiceOrder moves an open order to another day and changes its note.
func (s *Store) SetServiceOrder(ctx context.Context, id int64, day, note string) error {
	err := affected(s.db.ExecContext(ctx, `UPDATE service_orders SET day = ?, note = ? WHERE id = ? AND finished_at = ''`, day, note, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s.orderGone(ctx, id)
	}
	return err
}

// DeleteServiceOrder cancels an open order.
func (s *Store) DeleteServiceOrder(ctx context.Context, id int64) error {
	err := affected(s.db.ExecContext(ctx, `DELETE FROM service_orders WHERE id = ? AND finished_at = ''`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s.orderGone(ctx, id)
	}
	return err
}

// orderGone says why an order could not be changed: finished or not there.
func (s *Store) orderGone(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM service_orders WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrOrderClosed
	}
	return sql.ErrNoRows
}

// TickServiceItem marks an item of an open order done (at) or not done
// (zero at). What it means is recorded when the order is finished.
func (s *Store) TickServiceItem(ctx context.Context, itemID int64, at time.Time) error {
	var order int64
	var finished string
	err := s.db.QueryRowContext(ctx, `SELECT o.id, o.finished_at FROM service_items i JOIN service_orders o ON o.id = i.order_id
		WHERE i.id = ?`, itemID).Scan(&order, &finished)
	if err != nil {
		return err
	}
	if finished != "" {
		return ErrOrderClosed
	}
	return affected(s.db.ExecContext(ctx, `UPDATE service_items SET done_at = ? WHERE id = ?`, ts(at), itemID))
}

// FinishServiceOrder closes an order: each job ticked done is recorded done
// at its tick, each part ticked is recorded replaced then (a new part of the
// same name, slot and limits). Items not ticked stay as they were.
func (s *Store) FinishServiceOrder(ctx context.Context, id int64, at time.Time) error {
	o, err := s.ServiceOrder(ctx, id)
	if err != nil {
		return err
	}
	if o == nil {
		return sql.ErrNoRows
	}
	if !o.FinishedAt.IsZero() {
		return ErrOrderClosed
	}
	parts := map[int64]Consumable{}
	for _, it := range o.Items {
		if it.Kind != ServiceItemPart || it.DoneAt.IsZero() {
			continue
		}
		c, err := scanConsumable(s.db.QueryRowContext(ctx, `SELECT `+consumableCols+` FROM consumables WHERE id = ?`, it.RefID))
		if err == sql.ErrNoRows {
			continue // deleted meanwhile
		}
		if err != nil {
			return err
		}
		parts[it.ID] = c
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, `UPDATE service_orders SET finished_at = ? WHERE id = ? AND finished_at = ''`, ts(at), id)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrOrderClosed
		}
		return err
	}
	for _, it := range o.Items {
		if it.DoneAt.IsZero() {
			continue
		}
		switch it.Kind {
		case ServiceItemJob:
			if _, err := tx.ExecContext(ctx, `INSERT INTO service_done (job_id, done_at, order_id)
				SELECT id, ?, ? FROM service_jobs WHERE id = ?`, ts(it.DoneAt), id, it.RefID); err != nil {
				return err
			}
		case ServiceItemPart:
			old, ok := parts[it.ID]
			if !ok {
				continue
			}
			n := Consumable{PrinterID: old.PrinterID, Name: old.Name, OnSlot: old.OnSlot, Unit: old.Unit, Slot: old.Slot,
				LimitH: old.LimitH, LimitKg: old.LimitKg, InstalledAt: it.DoneAt}
			if err := installConsumable(ctx, tx, &n); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// ServiceHeld maps the printers with an open service order due by day
// (YYYY-MM-DD) to that order: they take no new print from the farm.
func (s *Store) ServiceHeld(ctx context.Context, day string) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, MIN(id) FROM service_orders WHERE finished_at = '' AND day <= ?
		GROUP BY printer_id`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var p string
		var id int64
		if err := rows.Scan(&p, &id); err != nil {
			return nil, err
		}
		out[p] = id
	}
	return out, rows.Err()
}

// Today is the local day as service orders name it.
func Today() string { return time.Now().Format("2006-01-02") }
