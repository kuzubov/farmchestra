package manage

import (
	"context"
	"testing"
	"time"
)

func TestCalendar(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local)
	m.now = func() time.Time { return now }
	// 22:00 Dec 5 to 02:00 Dec 6: 2 hours each day, ends on the 6th.
	print(t, st, "p1", time.Date(2026, 12, 5, 22, 0, 0, 0, time.Local), 4*time.Hour, "finished", "PLA", "#000000", 100)
	print(t, st, "p1", time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local), time.Hour, "failed", "PLA", "#000000", 20)
	print(t, st, "p1", time.Date(2025, 3, 1, 10, 0, 0, 0, time.Local), time.Hour, "finished", "PLA", "#000000", 5)

	r, err := m.Calendar(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Days) != 365 || r.First != 2025 {
		t.Fatalf("days %d first %d", len(r.Days), r.First)
	}
	d5, d6 := r.Days[338], r.Days[339]
	if d5.Date != "2026-12-05" || d5.Hours != 2 || d5.Good != 0 {
		t.Fatalf("5th %+v", d5)
	}
	if d6.Hours != 3 || d6.Good != 1 || d6.Failed != 1 || d6.Grams != 120 {
		t.Fatalf("6th %+v", d6)
	}
}
