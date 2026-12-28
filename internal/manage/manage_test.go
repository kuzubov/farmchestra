package manage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func open(t *testing.T) (*store.Store, *Manager) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, New(st)
}

// print records a print that ran from start for the given time and used
// grams of a material and colour.
func print(t *testing.T, st *store.Store, printerID string, start time.Time, d time.Duration, result, material, color string, grams float64) {
	t.Helper()
	ctx := context.Background()
	j := &store.Job{PrinterID: printerID, Name: "x", StartedAt: start}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJobPlan(ctx, j.ID, store.JobPlan{Filaments: []store.JobFilament{{Filament: 1, Type: material, Color: "#000000",
		LoadedType: material, LoadedColor: color, EstG: grams}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.EndJob(ctx, j.ID, result, "", start.Add(d)); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJobOutcome(ctx, j.ID, 0, -1, 100, []store.JobFilament{{Filament: 1, UsedG: grams, UsedSource: "slicer"}}); err != nil {
		t.Fatal(err)
	}
}

func TestPurchaseChecks(t *testing.T) {
	_, m := open(t)
	ctx := context.Background()
	for _, p := range []store.Purchase{
		{BoughtOn: "7.12.2026", Items: []store.PurchaseItem{{Kind: "nozzle", Qty: 1}}},
		{BoughtOn: "2026-12-07"},
		{BoughtOn: "2026-12-07", Items: []store.PurchaseItem{{Kind: "spoon", Qty: 1}}},
		{BoughtOn: "2026-12-07", Items: []store.PurchaseItem{{Kind: "filament", Qty: 1, Material: "PLA", UnitG: 1000}}},
		{BoughtOn: "2026-12-07", Items: []store.PurchaseItem{{Kind: "filament", Qty: 1, Color: "#ffffff", UnitG: 1000}}},
		{BoughtOn: "2026-12-07", Items: []store.PurchaseItem{{Kind: "nozzle", Qty: 0}}},
	} {
		if err := m.SavePurchase(ctx, &p); !errors.Is(err, ErrInput) {
			t.Errorf("%+v: %v", p, err)
		}
	}
	p := store.Purchase{BoughtOn: "2026-12-07", Shop: " Bambu ", Bundle: true, Price: 99.5, Currency: "eur", Items: []store.PurchaseItem{
		{Kind: "filament", Brand: "Bambu", Product: "PLA Matte", Material: "pla matte", Color: "ffffff", ColorName: "Ivory White", Qty: 4, UnitG: 1000},
		{Kind: "nozzle", Product: "0.4 hardened", Qty: 2, Color: "#123456", Material: "x"},
	}}
	if err := m.SavePurchase(ctx, &p); err != nil {
		t.Fatal(err)
	}
	list, err := m.Purchases(ctx)
	if err != nil || len(list) != 1 || len(list[0].Items) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	got := list[0]
	if got.Shop != "Bambu" || got.Currency != "EUR" || !got.Bundle || got.Items[0].Material != "PLA" || got.Items[0].Color != "#FFFFFF" ||
		got.Items[1].Color != "" || got.Items[1].Material != "" {
		t.Fatalf("saved %+v", got)
	}
	// Edit replaces the items.
	got.Items = got.Items[:1]
	if err := m.SavePurchase(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if list, _ := m.Purchases(ctx); len(list) != 1 || len(list[0].Items) != 1 {
		t.Fatalf("edited %+v", list)
	}
	if err := m.DeletePurchase(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.DeletePurchase(ctx, got.ID); !errors.Is(err, store.ErrPurchaseNotFound) {
		t.Fatal(err)
	}
}

func TestStock(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.Local) }
	m.now = func() time.Time { return day(10) }
	// Before anything was bought: not counted.
	print(t, st, "p1", day(1), time.Hour, "finished", "PLA", "#FFFFFF", 500)
	if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: "2026-12-02", Items: []store.PurchaseItem{
		{Kind: "filament", Brand: "Bambu", Material: "PLA", Color: "#FFFFFF", ColorName: "White", Qty: 3, UnitG: 1000},
		{Kind: "filament", Brand: "Elegoo", Material: "PLA", Color: "#FAFAFA", Qty: 1, UnitG: 1000}, // the same white
		{Kind: "filament", Material: "PETG", Color: "#000000", Qty: 1, UnitG: 1000},
	}}); err != nil {
		t.Fatal(err)
	}
	print(t, st, "p1", day(3), time.Hour, "finished", "PLA", "#F0F0F0", 300) // a spool a bit off white
	print(t, st, "p2", day(3), time.Hour, "failed", "PLA", "#FF0000", 50)    // red: never bought
	m.now = func() time.Time { return day(4) }
	if err := m.AddCount(ctx, &store.FilamentCount{Material: "petg", Color: "#000000", Grams: 700}); err != nil {
		t.Fatal(err)
	}
	print(t, st, "p1", day(5), time.Hour, "finished", "PETG", "#050505", 100)
	print(t, st, "p1", day(5), time.Hour, "finished", "PLA", "#FFFFFF", 200)

	s, err := m.Stock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Lines) != 2 {
		t.Fatalf("lines %+v", s.Lines)
	}
	pla, petg := s.Lines[1], s.Lines[0]
	if pla.Material != "PLA" || pla.BoughtG != 4000 || pla.Spools != 4 || pla.UsedG != 500 || pla.LeftG != 3500 || pla.Prints != 2 ||
		len(pla.Brands) != 2 || pla.ColorName != "White" {
		t.Errorf("pla %+v", pla)
	}
	if petg.Material != "PETG" || petg.LeftG != 600 || petg.UsedG != 100 || petg.LastCount.IsZero() {
		t.Errorf("petg %+v", petg)
	}
	if len(s.Unmatched) != 1 || s.Unmatched[0].Color != "#FF0000" || s.Unmatched[0].UsedG != 50 {
		t.Errorf("unmatched %+v", s.Unmatched)
	}
	if err := m.AddCount(ctx, &store.FilamentCount{Material: "PLA", Grams: 1}); !errors.Is(err, ErrInput) {
		t.Errorf("count without colour: %v", err)
	}
}

func TestReport(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		if err := st.AddPrinter(ctx, &printer.Config{ID: id, Name: id, Model: "Bambu Lab H2S"}); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := st.ListPrinters(ctx)
	a, b := list[0].ID, list[1].ID
	at := func(mon time.Month, d, h int) time.Time { return time.Date(2026, mon, d, h, 0, 0, 0, time.Local) }
	m.now = func() time.Time { return at(12, 11, 0) }                               // 10 days of December so far
	print(t, st, a, at(11, 30, 22), 4*time.Hour, "finished", "PLA", "#FFFFFF", 100) // 2 h in each month, ends in December
	print(t, st, a, at(12, 2, 0), 10*time.Hour, "finished", "PLA", "#FFFFFF", 300)
	print(t, st, b, at(12, 3, 0), 2*time.Hour, "failed", "PETG", "#000000", 20)
	print(t, st, b, at(12, 4, 0), 4*time.Hour, "finished", "PETG", "#000000", 80)
	if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: "2026-12-05", Price: 50, Currency: "EUR", Items: []store.PurchaseItem{
		{Kind: "nozzle", Qty: 2}}}); err != nil {
		t.Fatal(err)
	}
	if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: "2026-11-05", Currency: "EUR", Items: []store.PurchaseItem{
		{Kind: "plate", Qty: 1, Price: 30}}}); err != nil {
		t.Fatal(err)
	}
	r, err := m.Report(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Month != "2026-12" || r.Hours != 240 {
		t.Fatalf("period %s %v", r.Month, r.Hours)
	}
	tot := r.Total
	if tot.Prints != 4 || tot.Finished != 3 || tot.Failed != 1 || tot.Hours != 18 || tot.FilamentG != 500 || tot.Utilization != 3.75 {
		t.Errorf("total %+v", tot)
	}
	pa := r.Printers[0]
	if pa.Hours != 12 || pa.Utilization != 5 || pa.Prints != 2 || pa.FilamentG != 400 {
		t.Errorf("printer a %+v", pa)
	}
	if len(r.Materials) != 2 || r.Materials[0].Material != "PLA" || r.Materials[0].Grams != 400 {
		t.Errorf("materials %+v", r.Materials)
	}
	if len(r.Spend) != 1 || r.Spend[0].Amount != 50 {
		t.Errorf("spend %+v", r.Spend)
	}
	if len(r.Months) != 12 || r.Months[1].Month != "2026-11" || r.Months[1].Work.Prints != 0 || r.Months[1].Work.Hours != 2 || r.Months[1].Spend[0].Amount != 30 {
		t.Errorf("months %+v", r.Months[:2])
	}
	if _, err := m.Report(ctx, "12/2026"); !errors.Is(err, ErrInput) {
		t.Errorf("bad month: %v", err)
	}
}

// Filament without a chip is written off by material and colour: a part of it,
// or all, and then prints of the colour are not taken off the stock until some
// is bought again.
func TestWriteOff(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.Local) }
	white := func() (StockLine, *Stock) {
		t.Helper()
		s, err := m.Stock(ctx)
		if err != nil || len(s.Lines) != 1 {
			t.Fatalf("%+v %v", s, err)
		}
		return s.Lines[0], s
	}
	off := func(d int, grams float64, all bool, reason string) error {
		m.now = func() time.Time { return day(d) }
		return m.WriteOff(ctx, &store.FilamentWriteOff{Material: "pla", Color: "ffffff", Grams: grams, Reason: reason}, all)
	}
	buy := func(on string) {
		t.Helper()
		if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: on, Items: []store.PurchaseItem{
			{Kind: "filament", Material: "PLA", Color: "#FFFFFF", ColorName: "white", Qty: 1, UnitG: 1000}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := off(1, 0, true, store.OffEmpty); !errors.Is(err, ErrInput) {
		t.Errorf("not in the stock: %v", err)
	}
	buy("2026-12-01")
	print(t, st, "p1", day(2), time.Hour, "finished", "PLA", "#F4F4F4", 894.6)
	for _, bad := range []error{off(3, 0, false, store.OffThrown), off(3, 106, false, store.OffThrown), off(3, 5, false, "lost")} {
		if !errors.Is(bad, ErrInput) {
			t.Errorf("accepted: %v", bad)
		}
	}
	if err := off(3, 100, false, store.OffThrown); err != nil {
		t.Fatal(err)
	}
	if l, _ := white(); l.LeftG != 5 || l.OffG != 100 || l.MaxG != 900 || l.Done {
		t.Errorf("part written off %+v", l)
	}
	if err := off(4, 0, true, store.OffEmpty); err != nil {
		t.Fatal(err)
	}
	print(t, st, "p1", day(5), time.Hour, "finished", "PLA", "#FFFFFF", 30) // tails told to be white
	l, s := white()
	if l.LeftG != 0 || !l.Done || l.UsedG != 895 || len(s.WriteOffs) != 2 || s.WriteOffs[1].ColorName != "white" {
		t.Errorf("all written off %+v %+v", l, s.WriteOffs)
	}
	if len(s.Unmatched) != 1 || s.Unmatched[0].UsedG != 30 {
		t.Errorf("unmatched %+v", s.Unmatched)
	}
	if err := off(5, 0, true, store.OffEmpty); !errors.Is(err, ErrInput) {
		t.Errorf("written off twice: %v", err)
	}
	m.now = func() time.Time { return day(6) }
	if r, err := m.Filament(ctx, 4); err != nil || len(r.Lines) != 1 || r.Lines[0].Low || !r.Lines[0].Done {
		t.Errorf("forecast %+v %v", r, err)
	}
	// Bought again: from nothing, not from below it.
	buy("2026-12-06")
	if l, _ := white(); l.LeftG != 1000 || l.Done {
		t.Errorf("bought again %+v", l)
	}
	// An order from before the write-off, entered later, is not lost.
	buy("2026-12-03")
	if l, _ := white(); l.LeftG != 1970 {
		t.Errorf("late order %+v", l)
	}
	// Taken back.
	if err := m.DeleteWriteOff(ctx, s.WriteOffs[0].ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := white(); l.LeftG != 2070 || l.OffG != 5 {
		t.Errorf("taken back %+v", l)
	}
}

// A purchase entered on the day it was bought counts from when it was entered:
// prints earlier that day used other spools.
func TestStockSameDayPurchase(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	at := func(h int) time.Time { return time.Date(2026, 12, 10, h, 0, 0, 0, time.Local) }
	m.now = func() time.Time { return at(20) }
	print(t, st, "p1", at(6), time.Hour, "finished", "PLA", "#FFFFFF", 70) // leftovers in the morning
	if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: "2026-12-10", CreatedAt: at(12), Items: []store.PurchaseItem{
		{Kind: "filament", Material: "PLA", Color: "#FFFFFF", Qty: 1, UnitG: 1000}}}); err != nil {
		t.Fatal(err)
	}
	print(t, st, "p1", at(14), time.Hour, "finished", "PLA", "#FFFFFF", 30)
	s, err := m.Stock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Lines) != 1 || s.Lines[0].UsedG != 30 || s.Lines[0].LeftG != 970 {
		t.Errorf("lines %+v", s.Lines)
	}
}
