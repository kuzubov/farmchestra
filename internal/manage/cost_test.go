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
