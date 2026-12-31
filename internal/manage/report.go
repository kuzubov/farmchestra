package manage

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Work sums up prints: how many, how they ended, the hours they ran.
type Work struct {
	Prints   int `json:"prints"`   // that ended in the period
	Finished int `json:"finished"` // good (finished and not rejected)
	Rejected int `json:"rejected"` // finished, found bad by a person
	Failed   int `json:"failed"`
	Canceled int `json:"canceled"`
	// Products and BadProducts: what the prints of series among them gave.
	Products    int     `json:"products"`
	BadProducts int     `json:"bad_products"`
	Hours       float64 `json:"hours"` // print time inside the period
	// Utilization is the part of the period's time (so far) the printers
	// printed, in percent: 1 hour a day is 4.17 %.
	Utilization float64 `json:"utilization"`
	FilamentG   float64 `json:"filament_g"`
}

// PrinterWork is the work of one printer.
type PrinterWork struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Name  string `json:"name"`
	Model string `json:"model"`
	Work
}

// MaterialUse is the filament of one material and colour used in a period.
type MaterialUse struct {
	Material string  `json:"material"`
	Color    string  `json:"color"`
	Grams    float64 `json:"grams"`
}

// Spend is the money spent on purchases in one currency.
type Spend struct {
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
	Orders   int     `json:"orders"`
}

// MonthWork is one month of the overview.
type MonthWork struct {
	Month     string  `json:"month"` // YYYY-MM
	TasksDone int     `json:"tasks_done"`
	Work      Work    `json:"work"`
	Spend     []Spend `json:"spend"`
}

// Report is the work of the farm in one month.
type Report struct {
	Month     string        `json:"month"` // YYYY-MM
	From      time.Time     `json:"from"`
	To        time.Time     `json:"to"`    // end of the month or now, whichever is first
	Hours     float64       `json:"hours"` // time of the period so far
	TasksDone int           `json:"tasks_done"`
	Total     Work          `json:"total"` // utilization: of all printers together
	Printers  []PrinterWork `json:"printers"`
	Materials []MaterialUse `json:"materials"`
	Spend     []Spend       `json:"spend"`
	Months    []MonthWork   `json:"months"` // the last 12 months, newest first
}

// monthRange is the local month of "YYYY-MM" ("" = this month).
func (m *Manager) monthRange(month string) (time.Time, time.Time, error) {
	now := m.now()
	if month == "" {
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local), time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.Local), nil
	}
	t, err := time.ParseInLocation("2006-01", month, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: the month is YYYY-MM", ErrInput)
	}
	return t, t.AddDate(0, 1, 0), nil
}

// Report works out a month: tasks, prints, hours, utilization, filament and
// spending, per printer, and the last 12 months for comparison.
func (m *Manager) Report(ctx context.Context, month string) (*Report, error) {
	from, end, err := m.monthRange(month)
	if err != nil {
		return nil, err
	}
	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := m.store.FilamentUses(ctx)
	if err != nil {
		return nil, err
	}
	purchases, err := m.store.Purchases(ctx)
	if err != nil {
		return nil, err
	}
	r := &Report{Month: from.Format("2006-01"), From: from, Printers: []PrinterWork{}, Materials: []MaterialUse{}}
	work, byPrinter, err := m.work(ctx, from, end, len(printers), uses)
	if err != nil {
		return nil, err
	}
	r.To, r.Hours = clip(from, end, m.now())
	r.Total = work
	for _, p := range printers {
		pw := PrinterWork{ID: p.ID, Label: p.Label, Name: p.Name, Model: p.Model}
		if w := byPrinter[p.ID]; w != nil {
			pw.Work = *w
		}
		r.Printers = append(r.Printers, pw)
	}
	if r.TasksDone, err = m.store.TasksDone(ctx, from, end); err != nil {
		return nil, err
	}
	r.Materials = materials(uses, from, end)
	r.Spend = spend(purchases, from, end)

	for i := 0; i < 12; i++ {
		a := from.AddDate(0, -i, 0)
		b := a.AddDate(0, 1, 0)
		mw := MonthWork{Month: a.Format("2006-01")}
		w, _, err := m.work(ctx, a, b, len(printers), uses)
		if err != nil {
			return nil, err
		}
		mw.Work = w
		if mw.TasksDone, err = m.store.TasksDone(ctx, a, b); err != nil {
			return nil, err
		}
		mw.Spend = spend(purchases, a, b)
		r.Months = append(r.Months, mw)
	}
	return r, nil
}

// clip is the end of a period not later than now, and its length in hours.
func clip(from, end, now time.Time) (time.Time, float64) {
	to := end
	if now.Before(to) {
		to = now
	}
	if to.Before(from) {
		to = from
	}
	return to, to.Sub(from).Hours()
}

// work sums up the prints of [from, end) for the farm and per printer.
func (m *Manager) work(ctx context.Context, from, end time.Time, printers int, uses []store.FilamentUse) (Work, map[string]*Work, error) {
	jobs, err := m.store.ReportJobs(ctx, from, end)
	if err != nil {
		return Work{}, nil, err
	}
	now := m.now()
	to, hours := clip(from, end, now)
	total := Work{}
	by := map[string]*Work{}
	ended := map[int64]string{} // job -> printer, for the filament
	for _, j := range jobs {
		w := by[j.PrinterID]
		if w == nil {
			w = &Work{}
			by[j.PrinterID] = w
		}
		a, b := j.Start, j.End
		if b.IsZero() {
			b = now // still printing
		}
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		if b.After(a) {
			h := b.Sub(a).Hours()
			w.Hours += h
			total.Hours += h
		}
		if j.End.IsZero() || j.End.Before(from) || !j.End.Before(end) {
			continue
		}
		ended[j.ID] = j.PrinterID
		for _, x := range []*Work{w, &total} {
			x.Prints++
			if j.Pieces > 0 {
				ok, bad := units(j.Result, j.Rejected, j.Pieces, j.Good, j.Progress)
				x.Products += ok
				x.BadProducts += bad
			}
			switch {
			case j.Result == "finished" && j.Rejected:
				x.Rejected++
			case j.Result == "finished":
				x.Finished++
			case j.Result == "failed":
				x.Failed++
			case j.Result == "canceled":
				x.Canceled++
			}
		}
	}
	for _, u := range uses {
		if p, ok := ended[u.JobID]; ok {
			by[p].FilamentG += u.Grams
			total.FilamentG += u.Grams
		}
	}
	round := func(w *Work, n int) {
		if hours > 0 && n > 0 {
			w.Utilization = math.Round(w.Hours/(hours*float64(n))*10000) / 100
		}
		w.Hours = math.Round(w.Hours*100) / 100
		w.FilamentG = math.Round(w.FilamentG)
	}
	for _, w := range by {
		round(w, 1)
	}
	round(&total, printers)
	return total, by, nil
}

// materials sums the filament used by prints that ended in [from, end), by
// material and colour (colours closer than sameColor are one).
func materials(uses []store.FilamentUse, from, end time.Time) []MaterialUse {
	var out []MaterialUse
	for _, u := range uses {
		if u.At.Before(from) || !u.At.Before(end) {
			continue
		}
		mat, col := Material(u.Material), colorlab.Hex(u.Color)
		found := false
		for i := range out {
			if out[i].Material == mat && colorlab.Distance(out[i].Color, col) <= sameColor {
				out[i].Grams += u.Grams
				found = true
				break
			}
		}
		if !found {
			out = append(out, MaterialUse{Material: mat, Color: col, Grams: u.Grams})
		}
	}
	kept := []MaterialUse{}
	for _, x := range out {
		if x.Grams = math.Round(x.Grams); x.Grams >= 1 {
			kept = append(kept, x)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Grams > kept[j].Grams })
	return kept
}

// spend sums the orders bought in [from, end) by currency: the order's price,
// else the prices of its items.
func spend(purchases []store.Purchase, from, end time.Time) []Spend {
	by := map[string]*Spend{}
	var keys []string
	for _, p := range purchases {
		day, err := time.ParseInLocation(time.DateOnly, p.BoughtOn, time.Local)
		if err != nil || day.Before(from) || !day.Before(end) {
			continue
		}
		amount := p.Price
		if amount == 0 {
			for _, it := range p.Items {
				amount += it.Price
			}
		}
		s := by[p.Currency]
		if s == nil {
			s = &Spend{Currency: p.Currency}
			by[p.Currency] = s
			keys = append(keys, p.Currency)
		}
		s.Amount += amount
		s.Orders++
	}
	sort.Strings(keys)
	out := []Spend{}
	for _, k := range keys {
		s := *by[k]
		s.Amount = math.Round(s.Amount*100) / 100
		out = append(out, s)
	}
	return out
}
