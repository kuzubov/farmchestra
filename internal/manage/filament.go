package manage

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
)

// paceDays is the window the use per day is taken over (shorter while the
// farm has less history).
const paceDays = 30

// lowDays: a stock line that runs out sooner is shown as low.
const lowDays = 14

// FilamentLine is the use of one material and colour, and for a stock line
// how long what is left lasts at the recent pace.
type FilamentLine struct {
	Material  string    `json:"material"`
	Color     string    `json:"color"`
	ColorName string    `json:"color_name"`
	InStock   bool      `json:"in_stock"` // a stock line (bought or counted)
	LeftG     float64   `json:"left_g"`
	Weekly    []float64 `json:"weekly"` // grams per week, oldest first (as FilamentReport.Weeks)
	Last7     float64   `json:"last7"`
	Last30    float64   `json:"last30"`
	PerDay    float64   `json:"per_day"` // grams a day over the pace window
	// DaysLeft and RunOut: when the stock lasts at PerDay (nil: not used lately
	// or not a stock line).
	DaysLeft *float64   `json:"days_left,omitempty"`
	RunOut   *time.Time `json:"run_out,omitempty"`
	Low      bool       `json:"low"`  // runs out within lowDays, or nothing left
	Done     bool       `json:"done"` // written off: nothing left, and a person knows it
}

// FilamentReport is the filament used per week and the stock forecast.
type FilamentReport struct {
	Weeks    []time.Time    `json:"weeks"` // Monday of every week, oldest first
	PaceDays int            `json:"pace_days"`
	Total    FilamentLine   `json:"total"`
	Lines    []FilamentLine `json:"lines"`
}

func monday(t time.Time) time.Time {
	t = t.In(time.Local)
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
	wd := int(d.Weekday()+6) % 7 // Monday 0
	return d.AddDate(0, 0, -wd)
}

// Filament works out the use of the last weeks per material and colour and
// how long the stock lasts.
func (m *Manager) Filament(ctx context.Context, weeks int) (*FilamentReport, error) {
	if weeks < 1 || weeks > 104 {
		weeks = 12
	}
	stock, err := m.Stock(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := m.store.FilamentUses(ctx)
	if err != nil {
		return nil, err
	}
	now := m.now()
	first := monday(now).AddDate(0, 0, -7*(weeks-1))
	r := &FilamentReport{Lines: []FilamentLine{}}
	for i := 0; i < weeks; i++ {
		r.Weeks = append(r.Weeks, first.AddDate(0, 0, 7*i))
	}
	// The pace window: 30 days, or since the first print the farm knows.
	pace := float64(paceDays)
	if len(uses) > 0 {
		if d := now.Sub(uses[0].At).Hours() / 24; d < pace {
			pace = math.Max(1, d)
		}
	}
	r.PaceDays = int(math.Round(pace))

	var lines []*FilamentLine
	for _, s := range stock.Lines {
		lines = append(lines, &FilamentLine{Material: s.Material, Color: s.Color, ColorName: s.ColorName, InStock: true,
			LeftG: s.LeftG, Done: s.Done})
	}
	find := func(material, color string) *FilamentLine {
		var best *FilamentLine
		dist := 0.0
		for _, l := range lines {
			within := sameColor
			if l.InStock {
				within = useColor
			}
			if l.Material != material {
				continue
			}
			if d := colorlab.Distance(l.Color, color); d <= within && (best == nil || d < dist) {
				best, dist = l, d
			}
		}
		return best
	}
	r.Total.Weekly = make([]float64, weeks)
	for _, l := range lines {
		l.Weekly = make([]float64, weeks)
	}
	for _, u := range uses {
		mat, col := Material(u.Material), colorlab.Hex(u.Color)
		l := find(mat, col)
		if l == nil {
			l = &FilamentLine{Material: mat, Color: col, Weekly: make([]float64, weeks)}
			lines = append(lines, l)
		}
		age := now.Sub(u.At).Hours() / 24
		for _, x := range []*FilamentLine{l, &r.Total} {
			if w := int(u.At.Sub(first).Hours() / 24 / 7); u.At.After(first) && w < weeks {
				x.Weekly[w] += u.Grams
			}
			if age <= 7 {
				x.Last7 += u.Grams
			}
			if age <= pace {
				x.Last30 += u.Grams
			}
		}
	}
	finish := func(l *FilamentLine) {
		l.PerDay = l.Last30 / pace
		if l.InStock {
			switch {
			case l.Done:
			case l.LeftG <= 0:
				z := 0.0
				l.DaysLeft, l.Low = &z, true
			case l.PerDay > 0:
				d := l.LeftG / l.PerDay
				out := now.Add(time.Duration(d * 24 * float64(time.Hour)))
				l.DaysLeft, l.RunOut, l.Low = &d, &out, d < lowDays
			}
		}
		r1 := func(v float64) float64 { return math.Round(v*10) / 10 }
		for i := range l.Weekly {
			l.Weekly[i] = r1(l.Weekly[i])
		}
		l.Last7, l.Last30, l.PerDay = r1(l.Last7), r1(l.Last30), r1(l.PerDay)
		if l.DaysLeft != nil {
			v := r1(*l.DaysLeft)
			l.DaysLeft = &v
		}
	}
	finish(&r.Total)
	r.Total.Material = "All"
	for _, l := range lines {
		finish(l)
		used := false
		for _, g := range l.Weekly {
			used = used || g > 0
		}
		if (!l.InStock || l.Done) && !used {
			continue // neither in stock nor used in the weeks shown
		}
		if l.InStock {
			r.Total.LeftG += l.LeftG
		}
		r.Lines = append(r.Lines, *l)
	}
	// Stock lines that run out first, then the rest by recent use.
	sort.SliceStable(r.Lines, func(i, j int) bool {
		a, b := r.Lines[i], r.Lines[j]
		if a.InStock != b.InStock {
			return a.InStock
		}
		if a.InStock {
			da, db := math.Inf(1), math.Inf(1)
			if a.DaysLeft != nil {
				da = *a.DaysLeft
			}
			if b.DaysLeft != nil {
				db = *b.DaysLeft
			}
			if da != db {
				return da < db
			}
		}
		return a.Last30 > b.Last30
	})
	return r, nil
}
