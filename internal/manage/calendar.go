package manage

import (
	"context"
	"fmt"
	"math"
	"time"
)

// CalendarDay is the work of all printers on one local day.
type CalendarDay struct {
	Date   string  `json:"date"` // YYYY-MM-DD
	Good   int     `json:"good"` // prints that ended that day finished and not found bad
	Failed int     `json:"failed"`
	Hours  float64 `json:"hours"` // print hours of all printers that day (a print over midnight is split)
	Grams  float64 `json:"grams"` // filament of the prints that ended that day
}

// CalendarReport is one year, a day per entry from 1 January.
type CalendarReport struct {
	Year     int           `json:"year"`
	Printers int           `json:"printers"` // printers on the farm now (the most print hours a day is 24 each)
	First    int           `json:"first"`    // the year that has the first print, for the year picker
	Days     []CalendarDay `json:"days"`
}

// Calendar sums the prints of every day of a year.
func (m *Manager) Calendar(ctx context.Context, year int) (*CalendarReport, error) {
	now := m.now()
	if year == 0 {
		year = now.Year()
	}
	if year < 2000 || year > now.Year()+1 {
		return nil, fmt.Errorf("%w: no such year", ErrInput)
	}
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(1, 0, 0)
	r := &CalendarReport{Year: year, First: now.Year()}
	idx := map[string]int{}
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		idx[d.Format(time.DateOnly)] = len(r.Days)
		r.Days = append(r.Days, CalendarDay{Date: d.Format(time.DateOnly)})
	}
	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return nil, err
	}
	r.Printers = len(printers)
	jobs, err := m.store.ReportJobs(ctx, start, end)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		b := j.End
		if b.IsZero() {
			b = now
		}
		// Print hours, cut at local midnights.
		for a := maxTime(j.Start, start); a.Before(b) && a.Before(end); {
			day := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.Local)
			next := day.AddDate(0, 0, 1)
			to := minTime(b, next)
			if i, ok := idx[day.Format(time.DateOnly)]; ok {
				r.Days[i].Hours += to.Sub(a).Hours()
			}
			a = to
		}
		if j.End.IsZero() || j.End.Before(start) || !j.End.Before(end) {
			continue
		}
		i := idx[j.End.In(time.Local).Format(time.DateOnly)]
		if j.Result == "finished" && !j.Rejected {
			r.Days[i].Good++
		} else {
			r.Days[i].Failed++
		}
	}
	uses, err := m.store.FilamentUses(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range uses {
		if !u.At.IsZero() && u.At.Year() < r.First {
			r.First = u.At.Year()
		}
		if u.At.Before(start) || !u.At.Before(end) {
			continue
		}
		r.Days[idx[u.At.In(time.Local).Format(time.DateOnly)]].Grams += u.Grams
	}
	if len(jobs) > 0 && jobs[0].Start.Year() < r.First {
		r.First = jobs[0].Start.Year()
	}
	if first, err := m.store.FirstJobStart(ctx); err == nil && !first.IsZero() && first.Year() < r.First {
		r.First = first.Year()
	}
	for i := range r.Days {
		r.Days[i].Hours = math.Round(r.Days[i].Hours*100) / 100
		r.Days[i].Grams = math.Round(r.Days[i].Grams*10) / 10
	}
	return r, nil
}
