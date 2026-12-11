package manage

import (
	"context"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestPowerReadingsInCost(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.Local)
	m.now = func() time.Time { return day.Add(20 * time.Hour) }
	pc := printer.Config{ID: "p1", Label: "2", Brand: "bambu", Model: "Bambu Lab H2S", Host: "10.0.0.2"}
	if err := st.ResolvePrinter(ctx, &pc); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveCostSettings(ctx, CostSettings{KWhPrice: 0.5, Watts: map[string]float64{"Bambu Lab H2S": 150},
		IdleWatts: map[string]float64{"Bambu Lab H2S": 13}}); err != nil {
		t.Fatal(err)
	}
	// Server ran 08:00-18:00; printer online from 08:00; prints 10-12 and 14-15.
	if err := st.AddServerRuns(ctx, []store.ServerRun{{Start: day.Add(8 * time.Hour), Seen: day.Add(18 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertEvent(ctx, printer.Event{PrinterID: "p1", Time: day.Add(8 * time.Hour), Kind: "online"}); err != nil {
		t.Fatal(err)
	}
	print(t, st, "p1", day.Add(10*time.Hour), 2*time.Hour, "finished", "PLA", "#000000", 10)
	print(t, st, "p1", day.Add(14*time.Hour), time.Hour, "finished", "PLA", "#000000", 10)
	jobs, _ := st.ListJobs(ctx, "p1", 10)
	var first int64
	for _, j := range jobs {
		if j.StartedAt.Equal(day.Add(10 * time.Hour)) {
			first = j.ID
		}
	}
	// Wrong input is refused.
	for _, bad := range []store.PowerReading{
		{PrinterID: "p1", Kind: "idle", Watts: 10},
		{PrinterID: "nope", Kind: "print", KWh: 0.3, JobID: first},
		{PrinterID: "p1", Kind: "print", KWh: 0.3},
	} {
		if err := m.AddPowerReading(ctx, &bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	// Meter: 0.40 kWh over the 2 h print (200 W on average).
	for _, r := range []store.PowerReading{
		{PrinterID: "p1", Kind: "print", JobID: first, KWh: 0.4},
	} {
		if err := m.AddPowerReading(ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	pw, err := m.Power(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := pw.Printers[0]
	if p.PrintW != 150 || p.MeteredW != 200 || p.IdleW != 13 || len(p.Readings) != 1 {
		t.Fatalf("power %+v", p)
	}
	r, err := m.Cost(ctx, day, day.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	// Print 1 metered 0.40 kWh; print 2: 1 h x 150 W (the model's setting) = 0.15 kWh.
	if !near(r.Total.KWh, 0.55) || !near(r.Total.Power, 0.275) {
		t.Fatalf("print power %+v", r.Total)
	}
	// On 08:00-18:00 = 10 h (and the minute a run is last seen), printing 3 h:
	// 7 h idle x 13 W = 0.091 kWh.
	if len(r.Idle) != 1 || r.Idle[0].Hours < 7 || r.Idle[0].Hours > 7.05 || !near(r.IdleKWh, 0.09) {
		t.Fatalf("idle %+v", r.Idle)
	}
	if !near(r.WithIdle, r.Total.Total+r.IdleCost) || !near(r.PerGoodWithIdle, r.WithIdle/2) {
		t.Fatalf("with idle %v %v", r.WithIdle, r.PerGoodWithIdle)
	}
}
