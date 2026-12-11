package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestNozzleWork(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t0 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	// print adds an ended print of one hour; fils are extruder -> grams (metres 0: from grams).
	print := func(at time.Time, fils map[int]float64) {
		j := &Job{PrinterID: "h2d", StartedAt: at}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		var plan JobPlan
		var used []JobFilament
		n := 0
		for ext, g := range fils {
			n++
			plan.Filaments = append(plan.Filaments, JobFilament{Filament: n, Type: "PLA", Extruder: ext, Unit: -2})
			used = append(used, JobFilament{Filament: n, UsedG: g, UsedM: 0, UsedSource: UsedSlicer, RemainEndG: -1, RemainEndPct: -1})
		}
		if len(fils) > 0 {
			if err := st.SetJobPlan(ctx, j.ID, plan); err != nil {
				t.Fatal(err)
			}
		}
		if err := st.EndJob(ctx, j.ID, "finished", "", at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if len(used) > 0 {
			if err := st.SetJobOutcome(ctx, j.ID, 0, -1, 100, used); err != nil {
				t.Fatal(err)
			}
		}
	}
	print(t0.Add(-24*time.Hour), map[int]float64{0: 500}) // before any nozzle: not counted
	right := &Nozzle{PrinterID: "h2d", Extruder: 0, Diameter: 0.4, Type: "hardened steel", InstalledAt: t0}
	left := &Nozzle{PrinterID: "h2d", Extruder: 1, Diameter: 0.4, InstalledAt: t0}
	if st.InstallNozzle(ctx, right) != nil || st.InstallNozzle(ctx, left) != nil {
		t.Fatal("install")
	}
	print(t0.Add(time.Hour), map[int]float64{0: 100})         // right only
	print(t0.Add(3*time.Hour), map[int]float64{0: 10, 1: 20}) // both
	print(t0.Add(5*time.Hour), nil)                           // started at the printer: both
	newRight := &Nozzle{PrinterID: "h2d", Extruder: 0, Diameter: 0.4, InstalledAt: t0.Add(7 * time.Hour)}
	if err := st.InstallNozzle(ctx, newRight); err != nil {
		t.Fatal(err)
	}
	print(t0.Add(8*time.Hour), map[int]float64{0: 50}) // new right nozzle

	list, err := st.Nozzles(ctx, "h2d")
	if err != nil || len(list) != 3 || !list[2].RemovedAt.Equal(newRight.InstalledAt) {
		t.Fatalf("list %+v %v", list, err)
	}
	if err := st.NozzleWork(ctx, list); err != nil {
		t.Fatal(err)
	}
	by := map[int64]Nozzle{}
	for _, n := range list {
		by[n.ID] = n
	}
	check := func(name string, n Nozzle, prints int, g float64) {
		t.Helper()
		if n.Prints != prints || n.PrintS != int64(prints)*3600 || n.UsedG != g || (g > 0 && (!n.UsedMApprox || n.UsedM <= 0)) {
			t.Errorf("%s: %+v, want %d prints %v g", name, n, prints, g)
		}
	}
	check("old right", by[right.ID], 3, 110)
	check("left", by[left.ID], 2, 20)
	check("new right", by[newRight.ID], 1, 50)
	// 1 m of 1.75 mm PLA is about 2.98 g.
	if m := by[newRight.ID].UsedM; m < 16.5 || m > 17 {
		t.Errorf("50 g PLA = %v m", m)
	}
}
