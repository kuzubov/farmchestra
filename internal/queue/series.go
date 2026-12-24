package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// maxRows is the most rows a series may have.
const maxRows = 100

// SeriesInput is a new series or a change of one (Update: name, notes, status).
type SeriesInput struct {
	Name  string `json:"name"`
	Notes string `json:"notes"`
	// OnlyPrinters are the printers (ids) the series may use; empty = all.
	OnlyPrinters []string `json:"only_printers,omitempty"`
	// Rows: a variant of a product each, with the pieces, the pieces per plate
	// and the colour rule.
	Rows []TaskInput `json:"rows,omitempty"`
	// Mix puts the products of several rows on one plate, so that all of them
	// are ready at about the same time; rows whose colours do not fit into one
	// printer together become separate tasks.
	Mix    bool   `json:"mix,omitempty"`
	Status string `json:"status,omitempty"` // Update: active or paused
	// DueAt is when the series should be ready (RFC 3339, "" = no due time),
	// Quiet keeps its prints out of the quiet hours; nil keeps them (Update).
	DueAt *string `json:"due_at,omitempty"`
	Quiet *bool   `json:"quiet,omitempty"`
}

// rules are the due time and the quiet mark; given ones replace those of old.
func (in SeriesInput) rules(due time.Time, quiet bool) (time.Time, bool, error) {
	if in.DueAt != nil {
		due = time.Time{}
		if *in.DueAt != "" {
			t, err := time.Parse(time.RFC3339, *in.DueAt)
			if err != nil {
				return due, quiet, fmt.Errorf("%w: due_at is a time like 2026-12-31T17:00:00+01:00", ErrInput)
			}
			due = t
		}
	}
	if in.Quiet != nil {
		quiet = *in.Quiet
	}
	return due, quiet, nil
}

// SeriesView is a series with its rows.
type SeriesView struct {
	store.Series
	// Status: active, paused (no row goes on), done, or empty (its rows were
	// removed from the queue).
	Status string     `json:"status"`
	Rows   []TaskView `json:"rows"`
}

// CreateSeries adds a series: every row becomes a serial task at the end of
// the queue. Nothing is saved when a row cannot be printed.
func (q *Queue) CreateSeries(ctx context.Context, in SeriesInput) ([]*store.Task, error) {
	if len(in.Rows) == 0 || len(in.Rows) > maxRows {
		return nil, fmt.Errorf("%w: a series needs 1 to %d rows", ErrInput, maxRows)
	}
	for _, id := range in.OnlyPrinters {
		if _, ok := q.hub.Get(id); !ok {
			return nil, fmt.Errorf("%w: printer %s not found", ErrInput, id)
		}
	}
	sr := &store.Series{Name: strings.TrimSpace(in.Name), Notes: strings.TrimSpace(in.Notes)}
	due, quiet, err := in.rules(time.Time{}, false)
	if err != nil {
		return nil, err
	}
	if in.Mix && len(in.Rows) > 1 {
		return q.createMixed(ctx, sr, in)
	}
	var tasks []*store.Task
	for i, row := range in.Rows {
		if row.Pieces < 1 {
			return nil, fmt.Errorf("%w: row %d: pieces must be 1 to %d", ErrInput, i+1, maxPieces)
		}
		row.Name, row.Notes = "", ""
		t, p, err := q.newTask(ctx, row)
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		t.OnlyPrinters, t.DueAt, t.Quiet = in.OnlyPrinters, due, quiet
		if sr.Name == "" {
			sr.Name = p.Name
		}
		tasks = append(tasks, t)
	}
	if err := q.store.CreateSeries(ctx, sr, tasks); err != nil {
		return nil, err
	}
	q.log.Info("series added", "series", sr.ID, "name", sr.Name, "rows", len(tasks), "printers", in.OnlyPrinters)
	return tasks, nil
}

// SeriesList returns the series, newest first, each with its rows and how far
// they are.
func (q *Queue) SeriesList(ctx context.Context) ([]SeriesView, error) {
	list, err := q.store.ListSeries(ctx)
	if err != nil {
		return nil, err
	}
	printing, err := q.printing(ctx)
	if err != nil {
		return nil, err
	}
	out := []SeriesView{}
	for _, sr := range list {
		v := SeriesView{Series: sr, Rows: []TaskView{}}
		ids, err := q.store.SeriesTaskIDs(ctx, sr.ID)
		if err != nil {
			return nil, err
		}
		count := map[string]int{}
		for _, id := range ids {
			t, err := q.store.GetTask(ctx, id)
			if err != nil {
				return nil, err
			}
			s, err := q.taskState(ctx, *t, printing[id])
			if err != nil {
				q.log.Warn("series row", "series", sr.ID, "task", id, "err", err)
				continue
			}
			count[t.Status]++
			v.Rows = append(v.Rows, *s.view)
		}
		v.Status = seriesStatus(count)
		out = append(out, v)
	}
	return out, nil
}

func seriesStatus(count map[string]int) string {
	switch {
	case count[store.TaskActive] > 0:
		return store.TaskActive
	case count[store.TaskPaused] > 0:
		return store.TaskPaused
	case count[store.TaskDone] > 0:
		return store.TaskDone
	}
	return "empty"
}

// UpdateSeries changes the name and notes, and pauses or resumes the rows.
func (q *Queue) UpdateSeries(ctx context.Context, id int64, in SeriesInput) error {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return fmt.Errorf("%w: the series needs a name", ErrInput)
	}
	switch in.Status {
	case "", store.TaskActive, store.TaskPaused:
	default:
		return fmt.Errorf("%w: status is active or paused", ErrInput)
	}
	if err := q.store.UpdateSeries(ctx, store.Series{ID: id, Name: name, Notes: strings.TrimSpace(in.Notes)}); err != nil {
		return err
	}
	if in.DueAt != nil || in.Quiet != nil {
		ids, err := q.store.SeriesTaskIDs(ctx, id)
		if err != nil {
			return err
		}
		for _, tid := range ids {
			t, err := q.store.GetTask(ctx, tid)
			if err != nil {
				return err
			}
			due, quiet, err := in.rules(t.DueAt, t.Quiet)
			if err != nil {
				return err
			}
			if err := q.store.SetTaskRules(ctx, tid, due, quiet); err != nil {
				return err
			}
		}
	}
	if in.Status == "" {
		return nil
	}
	return q.store.SetSeriesPaused(ctx, id, in.Status == store.TaskPaused)
}

// DeleteSeries removes a series and its rows; not while one is printing.
func (q *Queue) DeleteSeries(ctx context.Context, id int64) error {
	ids, err := q.store.SeriesTaskIDs(ctx, id)
	if err != nil {
		return err
	}
	printing, err := q.printing(ctx)
	if err != nil {
		return err
	}
	for _, t := range ids {
		for _, n := range printing[t] {
			if n > 0 {
				return ErrPrinting
			}
		}
	}
	unused := q.unusedMixes(ctx, ids)
	if err := q.store.DeleteSeries(ctx, id); err != nil {
		return err
	}
	q.dropMixes(ctx, unused)
	q.log.Info("series removed", "series", id, "rows", len(ids))
	return nil
}
