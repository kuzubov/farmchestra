package manage

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// defaultIdleWatts is a typical draw of a printer that is on and not printing
// (screen, controller, fans; bed and nozzle cold), as measured on the owner's
// printers in December 2026.
func defaultIdleWatts(model string) float64 {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "h2d"):
		return 28
	case strings.Contains(m, "h2s"):
		return 26
	case strings.Contains(m, "a2"), strings.Contains(m, "a1"):
		return 8
	case strings.Contains(m, "k2"):
		return 24
	}
	return 20
}

// PrinterPower is how much a printer draws: the setting of its model (idle
// and printing), and what its metered prints show.
type PrinterPower struct {
	PrinterID string  `json:"printer_id"`
	Label     string  `json:"label"`
	Name      string  `json:"name"`
	Model     string  `json:"model"`
	IdleW     float64 `json:"idle_w"`
	PrintW    float64 `json:"print_w"`
	// MeteredKWh and MeteredHours: the metered prints summed; MeteredW their
	// average power (0: no metered print), a hint for the model's setting.
	MeteredKWh   float64              `json:"metered_kwh"`
	MeteredHours float64              `json:"metered_hours"`
	MeteredW     float64              `json:"metered_w"`
	Readings     []store.PowerReading `json:"readings"` // newest first
}

// PowerReport is the power of every printer and the readings it comes from.
type PowerReport struct {
	Printers []PrinterPower `json:"printers"`
	KWhPrice float64        `json:"kwh_price"`
	Currency string         `json:"currency"`
}

func jobHours(r store.PowerReading) float64 {
	if r.JobStart.IsZero() || !r.JobEnd.After(r.JobStart) {
		return 0
	}
	return r.JobEnd.Sub(r.JobStart).Hours()
}

// powerOf works out the power of every printer; byJob is the measured kWh of
// the prints that have a reading.
func (m *Manager) powerOf(ctx context.Context, set CostSettings) (map[string]*PrinterPower, []*PrinterPower, map[int64]float64, error) {
	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	readings, err := m.store.PowerReadings(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	by := map[string]*PrinterPower{}
	var list []*PrinterPower
	for _, p := range printers {
		pp := &PrinterPower{PrinterID: p.ID, Label: p.Label, Name: p.Name, Model: p.Model, Readings: []store.PowerReading{}}
		by[p.ID] = pp
		list = append(list, pp)
	}
	byJob := map[int64]float64{}
	for _, r := range readings {
		pp := by[r.PrinterID]
		if pp == nil || r.Kind != store.PowerPrint {
			continue // printer removed
		}
		pp.Readings = append(pp.Readings, r)
		if _, dup := byJob[r.JobID]; dup {
			continue // the newest reading of a print counts
		}
		byJob[r.JobID] = r.KWh
		if h := jobHours(r); h > 0 {
			pp.MeteredKWh += r.KWh
			pp.MeteredHours += h
		}
	}
	for _, pp := range list {
		pp.IdleW, pp.PrintW = set.IdleWatts[pp.Model], set.Watts[pp.Model]
		if pp.IdleW <= 0 {
			pp.IdleW = defaultIdleWatts(pp.Model)
		}
		if pp.PrintW <= 0 {
			pp.PrintW = defaultWatts(pp.Model)
		}
		if pp.MeteredHours > 0 {
			pp.MeteredW = math.Round(pp.MeteredKWh * 1000 / pp.MeteredHours)
		}
		pp.MeteredKWh = math.Round(pp.MeteredKWh*1000) / 1000
		pp.MeteredHours = math.Round(pp.MeteredHours*100) / 100
	}
	return by, list, byJob, nil
}

// Power reports the power of every printer.
func (m *Manager) Power(ctx context.Context) (*PowerReport, error) {
	set, err := m.CostSettings(ctx)
	if err != nil {
		return nil, err
	}
	_, list, _, err := m.powerOf(ctx, set)
	if err != nil {
		return nil, err
	}
	r := &PowerReport{Printers: []PrinterPower{}, KWhPrice: set.KWhPrice, Currency: set.Currency}
	for _, p := range list {
		r.Printers = append(r.Printers, *p)
	}
	return r, nil
}

// AddPowerReading keeps a meter reading: the kWh of one print.
func (m *Manager) AddPowerReading(ctx context.Context, r *store.PowerReading) error {
	r.Note = strings.TrimSpace(r.Note)
	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, p := range printers {
		found = found || p.ID == r.PrinterID
	}
	if !found {
		return fmt.Errorf("%w: no such printer", ErrInput)
	}
	switch r.Kind {
	case store.PowerPrint:
		if r.KWh <= 0 || r.KWh > 100 {
			return fmt.Errorf("%w: the print's energy is 0 to 100 kWh", ErrInput)
		}
		job, err := m.store.GetJob(ctx, r.JobID)
		if err != nil || job == nil {
			return fmt.Errorf("%w: choose the print the meter measured", ErrInput)
		}
		if job.PrinterID != r.PrinterID {
			return fmt.Errorf("%w: that print ran on another printer", ErrInput)
		}
		if job.EndedAt.IsZero() {
			return fmt.Errorf("%w: the print has not ended yet", ErrInput)
		}
		r.Watts = 0
	default:
		return fmt.Errorf("%w: kind is print (idle power is set per model in Settings)", ErrInput)
	}
	r.At = m.now()
	return m.store.AddPowerReading(ctx, r)
}

// DeletePowerReading removes a reading made by mistake.
func (m *Manager) DeletePowerReading(ctx context.Context, id int64) error {
	return m.store.DeletePowerReading(ctx, id)
}

// IdlePower is the electricity of one printer while it was on and not printing.
type IdlePower struct {
	PrinterID string  `json:"printer_id"`
	Label     string  `json:"label"`
	Model     string  `json:"model"`
	Hours     float64 `json:"hours"`
	Watts     float64 `json:"watts"`
	KWh       float64 `json:"kwh"`
	Cost      float64 `json:"cost"`
}

// idlePower works out the hours every printer was on and not printing in
// [from, to) (the farm saw it online; time the farm server did not run is not
// known and not counted) and what that cost.
func (m *Manager) idlePower(ctx context.Context, from, to time.Time, list []*PrinterPower, kwhPrice float64) ([]IdlePower, error) {
	now := m.now()
	if to.IsZero() || to.After(now) {
		to = now
	}
	if from.IsZero() {
		runs, err := m.store.ServerRuns(ctx, time.Time{}, to)
		if err != nil {
			return nil, err
		}
		if len(runs) == 0 {
			return []IdlePower{}, nil
		}
		from = runs[0].Start
	}
	from = from.Truncate(time.Minute)
	if !to.After(from) {
		return []IdlePower{}, nil
	}
	runs, err := m.store.ServerRuns(ctx, from, to)
	if err != nil {
		return nil, err
	}
	conn, err := m.store.ConnectivityBefore(ctx, from)
	if err != nil {
		return nil, err
	}
	events, err := m.store.EventsOfKinds(ctx, []string{"online", "offline", "bed_clear"}, from, to)
	if err != nil {
		return nil, err
	}
	jobs, err := m.store.ReportJobs(ctx, from, to)
	if err != nil {
		return nil, err
	}
	out := []IdlePower{}
	for _, p := range list {
		var evs []store.EventAt
		for _, e := range events {
			if e.PrinterID == p.PrinterID {
				evs = append(evs, e)
			}
		}
		var pj []store.ReportJob
		for _, j := range jobs {
			if j.PrinterID == p.PrinterID {
				pj = append(pj, j)
			}
		}
		c, known := conn[p.PrinterID]
		tl := paintMinutes(from, to, now, runs, known && c.Online, evs, pj)
		mins := 0
		for _, v := range tl.min {
			if v == minIdle || v == minWait {
				mins++
			}
		}
		ip := IdlePower{PrinterID: p.PrinterID, Label: p.Label, Model: p.Model, Hours: float64(mins) / 60, Watts: p.IdleW}
		ip.KWh = ip.Hours * ip.Watts / 1000
		ip.Cost = ip.KWh * kwhPrice
		ip.Hours, ip.KWh, ip.Cost = math.Round(ip.Hours*100)/100, math.Round(ip.KWh*1000)/1000, math.Round(ip.Cost*100)/100
		out = append(out, ip)
	}
	return out, nil
}
