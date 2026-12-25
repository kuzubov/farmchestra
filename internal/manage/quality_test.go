package manage

import (
	"context"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestQualityReports(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	at := func(h, min int) time.Time {
		return day.Add(time.Duration(h)*time.Hour + time.Duration(min)*time.Minute)
	}
	m.now = func() time.Time { return at(23, 0) }
	ids := map[string]string{}
	for _, l := range []string{"a", "b"} {
		c := &printer.Config{Name: l, Label: l, Model: "Bambu Lab H2S"}
		if err := st.AddPrinter(ctx, c); err != nil {
			t.Fatal(err)
		}
		ids[l] = c.ID
	}
	run, err := st.StartServerRun(ctx, at(8, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.TouchServerRun(ctx, run, at(22, 59)); err != nil {
		t.Fatal(err)
	}
	job := func(p string, a, b time.Time, result string, est time.Duration, progress int, grams float64, stop string) int64 {
		t.Helper()
		j := &store.Job{PrinterID: ids[p], Name: "job", StartedAt: a}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobPlan(ctx, j.ID, store.JobPlan{Model: "Bambu Lab H2S", EstTimeS: int(est.Seconds()),
			Filaments: []store.JobFilament{{Filament: 1, Type: "PLA", Color: "#000000", EstG: grams}}}); err != nil {
			t.Fatal(err)
		}
		if err := st.EndJob(ctx, j.ID, result, "", b); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobOutcome(ctx, j.ID, 0, -1, progress, []store.JobFilament{{Filament: 1, UsedG: grams, UsedSource: "slicer"}}); err != nil {
			t.Fatal(err)
		}
		if stop != "" {
			if err := st.SetJobStopReason(ctx, j.ID, stop); err != nil {
				t.Fatal(err)
			}
		}
		return j.ID
	}
	job("a", at(9, 0), at(10, 0), "finished", 50*time.Minute, 100, 10, "")
	if _, err := st.InsertEvent(ctx, printer.Event{PrinterID: ids["a"], Kind: "bed_clear", Time: at(10, 30)}); err != nil {
		t.Fatal(err)
	}
	job("a", at(11, 0), at(12, 0), "failed", time.Hour, 40, 20, "Bad first layer")
	bad := job("a", at(12, 20), at(13, 0), "finished", 40*time.Minute, 100, 30, "")
	if err := st.RejectJob(ctx, bad, "Poor quality", at(14, 0)); err != nil {
		t.Fatal(err)
	}
	job("a", at(14, 0), at(14, 1), "canceled", time.Hour, 0, 0, "wrong build plate")
	job("b", at(9, 0), at(11, 0), "finished", 100*time.Minute, 100, 50, "")

	from, to := day, day.AddDate(0, 0, 1)
	d, err := m.Downtime(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	// a: 30 min to the bed clear, 20 and 60 min to the next prints, then
	// the canceled print waits until the server stopped (23:00).
	var a PrinterDowntime
	for _, p := range d.Printers {
		if p.Label == "a" {
			a = p
		}
	}
	if a.ByHow[WaitCleared] != 1 || a.ByHow[WaitNextJob] != 2 || a.MaxMin < 500 {
		t.Fatalf("printer a waits %+v", a)
	}
	if d.ByHour[10] != 0.5 || d.Longest[0].JobID == 0 {
		t.Fatalf("by hour %v, longest %+v", d.ByHour, d.Longest)
	}
	if none, err := m.Downtime(ctx, from.AddDate(-1, 0, 0), to.AddDate(-1, 0, 0)); err != nil || none.Longest == nil {
		t.Fatalf("no waits: longest %v, %v: the page needs a list", none, err)
	}

	f, err := m.Failures(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if f.Total.Prints != 4 || f.Total.Bad != 2 || f.Total.Failed != 1 || f.Total.Rejected != 1 || f.NotStarted != 1 ||
		f.Total.Rate != 0.5 || f.Total.WasteG != 50 {
		t.Fatalf("failures total %+v, not started %d", f.Total, f.NotStarted)
	}
	if len(f.List) != 2 || f.List[0].Kind != "rejected" || f.List[0].Reason != "Poor quality" || f.List[1].Reason != "Bad first layer" {
		t.Fatalf("failure list %+v", f.List)
	}
	if f.Printers[0].Name != "a" || f.Printers[0].Bad != 2 || f.Materials[0].Name != "PLA" {
		t.Fatalf("groups %+v %+v", f.Printers, f.Materials)
	}

	e, err := m.Estimates(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	// a: 60/50 and 40/40; b: 120/100.
	if e.Total.Prints != 3 || e.Total.Median != 1.2 || e.Total.Low != 1 || e.Total.High != 1.2 {
		t.Fatalf("estimates total %+v", e.Total)
	}
	ratio := map[string]float64{}
	for _, p := range e.Printers {
		ratio[p.Name] = p.Ratio
	}
	if len(e.Printers) != 2 || ratio["a"] != 1.111 || ratio["b"] != 1.2 {
		t.Fatalf("estimates printers %+v", e.Printers)
	}
}
