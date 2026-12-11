package manage

import (
	"context"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

func TestFilamentForecast(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local) // a Wednesday
	m.now = func() time.Time { return now }
	if err := m.SavePurchase(ctx, &store.Purchase{BoughtOn: "2026-11-01", Items: []store.PurchaseItem{
		{Kind: "filament", Material: "PLA", Color: "#000000", ColorName: "black", Qty: 1, UnitG: 1000},
	}}); err != nil {
		t.Fatal(err)
	}
	// 30 days of history: 600 g black in the last 30 days = 20 g a day; 400 g left (the first
	// print was before the purchase) = 20 days.
	print(t, st, "p1", now.AddDate(0, 0, -40), time.Hour, "finished", "PLA", "#000000", 10) // starts the history
	print(t, st, "p1", now.AddDate(0, 0, -20), time.Hour, "finished", "PLA", "#000000", 300)
	print(t, st, "p1", now.AddDate(0, 0, -2), time.Hour, "finished", "PLA", "#000000", 300)
	print(t, st, "p1", now.AddDate(0, 0, -1), time.Hour, "finished", "PETG", "#FF0000", 50) // never bought

	r, err := m.Filament(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Weeks) != 4 || r.Weeks[3].Weekday() != time.Monday || r.PaceDays != 30 {
		t.Fatalf("weeks %v pace %d", r.Weeks, r.PaceDays)
	}
	if len(r.Lines) != 2 || !r.Lines[0].InStock || r.Lines[1].InStock {
		t.Fatalf("lines %+v", r.Lines)
	}
	b := r.Lines[0]
	if b.LeftG != 400 || b.PerDay != 20 || b.DaysLeft == nil || *b.DaysLeft != 20 || b.Low {
		t.Fatalf("black %+v days %v", b, b.DaysLeft)
	}
	if b.Last7 != 300 || b.Weekly[3] != 300 {
		t.Fatalf("black week %+v", b)
	}
	if r.Total.Last7 != 350 || r.Total.LeftG != 400 {
		t.Fatalf("total %+v", r.Total)
	}
}
