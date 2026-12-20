package queue

import (
	"testing"
	"time"
)

func TestNightWindow(t *testing.T) {
	w := NightWindow{From: "18:00", To: "07:00"}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 20, h, m, 0, 0, time.Local) }
	for _, c := range []struct {
		h, m int
		in   bool
	}{{17, 59, false}, {18, 0, true}, {23, 30, true}, {0, 0, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}} {
		if got := w.In(at(c.h, c.m)); got != c.in {
			t.Errorf("%02d:%02d in = %v, want %v", c.h, c.m, got, c.in)
		}
	}
	day := NightWindow{From: "01:00", To: "05:00"}
	if !day.In(at(3, 0)) || day.In(at(6, 0)) {
		t.Error("window inside one day")
	}
	if (NightWindow{From: "18:00", To: "18:00"}).check() == nil || (NightWindow{From: "25:00", To: "07:00"}).check() == nil {
		t.Error("bad windows accepted")
	}
}

// A printer free at 14:00 with plates of 1, 2 and 10 hours: by day the short
// ones first, so the 10-hour plate starts at 17:00... still day: the 2-hour one
// is shorter. Free at 17:00: 1 h ends 18:00 (night): then the 10-hour plate.
func TestNightOrder(t *testing.T) {
	w := NightWindow{From: "18:00", To: "07:00"}
	h := 3600.0
	durs := []float64{10 * h, 1 * h, 2 * h}
	dur := func(i int) float64 { return durs[i] }
	now := time.Date(2026, 12, 20, 14, 0, 0, 0, time.Local)
	got := nightOrder([]int{0, 1, 2}, dur, 0, now, w.In)
	if got[0] != 1 || got[1] != 2 || got[2] != 0 {
		t.Errorf("from 14:00: %v, want short ones first [1 2 0]", got)
	}
	got = nightOrder([]int{0, 1, 2}, dur, 3*h, now, w.In) // free at 17:00
	if got[0] != 1 || got[1] != 0 || got[2] != 2 {
		t.Errorf("from 17:00: %v, want [1 0 2]", got)
	}
	got = nightOrder([]int{0, 1, 2}, dur, 6*h, now, w.In) // free at 20:00
	if got[0] != 0 {
		t.Errorf("from 20:00: %v, want the 10-hour plate first", got)
	}
}
