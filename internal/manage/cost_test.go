package manage

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.011 }

func TestCost(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	pc := printer.Config{ID: "p1", Label: "2", Brand: "bambu", Model: "Bambu Lab H2S", Host: "10.0.0.2"}
	if err := st.ResolvePrinter(ctx, &pc); err != nil {
		t.Fatal(err)
	}
	// A bundle: 80 EUR for 3 kg white + 5 kg black, no item prices: 10 EUR/kg.
	if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: "2026-12-01", Bundle: true, Price: 80, Currency: "EUR", Items: []store.PurchaseItem{
		{Kind: "filament", Material: "PLA", Color: "#FFFFFF", ColorName: "white", Qty: 3, UnitG: 1000},
		{Kind: "filament", Material: "PLA", Color: "#000000", ColorName: "black", Qty: 5, UnitG: 1000},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveCostSettings(ctx, CostSettings{KWhPrice: 0.5, Watts: map[string]float64{"Bambu Lab H2S": 200}}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	print(t, st, pc.ID, start, 2*time.Hour, "finished", "PLA", "#FFFFFF", 100)               // 1.00 + 0.20
	print(t, st, pc.ID, start.Add(3*time.Hour), time.Hour, "failed", "PLA", "#000000", 50)   // 0.50 + 0.10
	print(t, st, pc.ID, start.Add(5*time.Hour), time.Hour, "finished", "PLA", "#00FF00", 20) // green: PLA average 10/kg

	r, err := m.Cost(ctx, start.Add(-time.Hour), start.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if r.Settings.Currency != "EUR" || len(r.Prices) != 2 || !near(r.Prices[0].PerKg, 10) {
		t.Fatalf("settings %+v prices %+v", r.Settings, r.Prices)
	}
	tot := r.Total
	if tot.Prints != 3 || tot.Good != 2 || tot.Failed != 1 {
		t.Fatalf("counts %+v", tot)
	}
	// Material 1.00 + 0.50 + 0.20; power (2+1+1) h * 0.2 kW * 0.5.
	if !near(tot.Material, 1.70) || !near(tot.Power, 0.40) || !near(tot.Total, 2.10) || !near(tot.Waste, 0.60) {
		t.Fatalf("sums %+v", tot)
	}
	if !near(tot.PerGood, 1.05) || !near(tot.GuessedG, 20) {
		t.Fatalf("per good / guessed %+v", tot)
	}
	if len(r.Projects) != 1 || r.Projects[0].ID != 0 || len(r.Projects[0].Variants) != 1 {
		t.Fatalf("projects %+v", r.Projects)
	}
}

func TestVariantOf(t *testing.T) {
	for _, c := range [][3]string{
		{"slicer/B 140mm/B.3mf", "job", "B 140mm"},
		{"slicer/A.3mf", "job", "A"},
		{"", "P0025_b_h2s_plate1", "P0025_b_h2s_plate1"},
	} {
		if got := variantOf(c[0], c[1]); got != c[2] {
			t.Errorf("%q: %q", c[0], got)
		}
	}
}

func TestCopyCost(t *testing.T) {
	// Plate 1: two good prints and one failed, plate 2: one good print; the
	// project has 3 plates, so no whole copy is known yet.
	byPlate := map[int]*CostPlate{
		1: {Plate: 1, Prints: 3, Good: 2, Units: 2, Grams: 300, Hours: 6, Material: 6, Power: 1.5, Total: 7.5},
		2: {Plate: 2, Prints: 1, Good: 1, Units: 1, Grams: 50, Hours: 1, Material: 1, Power: 0.25, Total: 1.25},
	}
	var v CostVariant
	v.copyCost(byPlate, 3)
	c := v.Copy
	if c.Total != 5 || c.Grams != 200 || c.Hours != 4 || c.Plates != 3 || c.Priced != 2 || c.Copies != 0 {
		t.Fatalf("copy %+v", c)
	}
	if len(v.Plates) != 2 || v.Plates[0].Plate != 1 || v.Plates[0].Total != 3.75 {
		t.Fatalf("plates %+v", v.Plates)
	}
	// Every plate printed: whole copies = fewest good prints of a plate.
	v.copyCost(map[int]*CostPlate{
		1: {Plate: 1, Prints: 2, Good: 2, Units: 2, Total: 4},
		2: {Plate: 2, Prints: 3, Good: 3, Units: 3, Total: 3},
	}, 2)
	if v.Copy.Total != 3 || v.Copy.Copies != 2 || v.Copy.Priced != 2 {
		t.Fatalf("whole copies %+v", v.Copy)
	}
}

// A print of only some things of a plate is no plate of its own: its cost goes
// to the plate it completes.
func TestCostPartPrint(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	pc := printer.Config{ID: "p1", Label: "2", Brand: "bambu", Model: "Bambu Lab H2S", Host: "10.0.0.2"}
	if err := st.ResolvePrinter(ctx, &pc); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	for i, x := range []struct {
		task  int
		name  string
		grams float64
	}{{13, "cutter_13", 80}, {1013, "cutter_13 (only X)", 40}} {
		j := &store.Job{PrinterID: pc.ID, Name: "x", TaskPlate: x.task, StartedAt: start.Add(time.Duration(i) * 3 * time.Hour)}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobPlan(ctx, j.ID, store.JobPlan{Plate: 13, PlateName: x.name,
			Filaments: []store.JobFilament{{Filament: 1, Type: "PLA", Color: "#FFFFFF", EstG: x.grams}}}); err != nil {
			t.Fatal(err)
		}
		if err := st.EndJob(ctx, j.ID, "finished", "", j.StartedAt.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobOutcome(ctx, j.ID, 0, -1, 100, []store.JobFilament{{Filament: 1, UsedG: x.grams, UsedSource: "slicer"}}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := m.Cost(ctx, start.Add(-time.Hour), start.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if s := r.Total; s.Prints != 2 || s.Good != 2 || s.Units != 1 || s.Parts != 1 || !near(s.Grams, 120) || !near(s.PerGood, s.Total) {
		t.Fatalf("total %+v", s)
	}
	pl := r.Projects[0].Variants[0].Plates
	if len(pl) != 1 || pl[0].Plate != 13 || pl[0].Name != "cutter_13" || pl[0].Units != 1 || !near(pl[0].Grams, 120) {
		t.Fatalf("plates %+v", pl)
	}
}
