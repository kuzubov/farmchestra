package manage

import (
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

func TestPaintMinutes(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	end := day.AddDate(0, 0, 1)
	now := at(20, 0)
	// Server ran 8:00 - 18:00 (last mark 17:59).
	runs := []store.ServerRun{{Start: at(8, 0), Seen: at(17, 59)}}
	evs := []store.EventAt{
		{Kind: "online", At: at(9, 0)},
		{Kind: "bed_clear", At: at(10, 50)},
		{Kind: "offline", At: at(16, 0)},
	}
	jobs := []store.ReportJob{
		{Start: at(9, 15), End: at(10, 30), Result: "finished"}, // waits 10:30 - 10:50
		{Start: at(12, 0), End: at(13, 0), Result: "failed"},    // waits until offline at 16:00
	}
	tl := paintMinutes(day, end, now, runs, false, evs, jobs)
	cells := hourCells(tl, day, 1)
	want := map[int]HourCell{
		7:  {0, 0, 0, 60, 0},
		8:  {0, 0, 60, 0, 0},
		9:  {45, 0, 0, 0, 0},
		10: {30, 20, 0, 0, 0},
		11: {0, 0, 0, 0, 0},
		12: {60, 0, 0, 0, 0},
		13: {0, 60, 0, 0, 0},
		15: {0, 60, 0, 0, 0},
		16: {0, 0, 60, 0, 0},
		18: {0, 0, 0, 60, 0},
		20: {0, 0, 0, 0, 60},
	}
	for h, w := range want {
		if cells[h] != w {
			t.Errorf("hour %d: got %v, want %v", h, cells[h], w)
		}
	}
}

// A job still open when the printer went off (its end never seen) is not
// painted as printing over the hours the printer was off.
func TestPaintOpenJobStopsWhenOff(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	end := day.AddDate(0, 0, 1)
	now := at(20, 0)
	runs := []store.ServerRun{{Start: at(8, 0), Seen: at(17, 59)}}
	evs := []store.EventAt{
		{Kind: "online", At: at(9, 0)},
		{Kind: "offline", At: at(12, 0)},
	}
	jobs := []store.ReportJob{{Start: at(10, 0)}} // open
	tl := paintMinutes(day, end, now, runs, false, evs, jobs)
	cells := hourCells(tl, day, 1)
	want := map[int]HourCell{
		10: {60, 0, 0, 0, 0},
		11: {60, 0, 0, 0, 0},
		12: {0, 0, 60, 0, 0},
		17: {0, 0, 60, 0, 0},
		18: {0, 0, 0, 60, 0},
	}
	for h, w := range want {
		if cells[h] != w {
			t.Errorf("hour %d: got %v, want %v", h, cells[h], w)
		}
	}
}

// A print with a known end printed also while the farm server was off; one
// only found ended later does not cover those hours.
func TestPaintKnownEndOverServerOff(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	end := day.AddDate(0, 0, 1)
	runs := []store.ServerRun{{Start: at(8, 0), Seen: at(11, 59)}}
	evs := []store.EventAt{{Kind: "online", At: at(8, 0)}}
	for _, known := range []bool{true, false} {
		jobs := []store.ReportJob{{Start: at(10, 0), End: at(14, 0), Result: "finished", EndKnown: known}}
		cells := hourCells(paintMinutes(day, end, at(20, 0), runs, false, evs, jobs), day, 1)
		want := HourCell{60, 0, 0, 0, 0}
		if !known {
			want = HourCell{0, 0, 0, 60, 0}
		}
		if cells[13] != want {
			t.Errorf("known %v: hour 13 %v, want %v", known, cells[13], want)
		}
		if cells[14] != (HourCell{0, 0, 0, 60, 0}) {
			t.Errorf("known %v: hour 14 %v, want server off", known, cells[14])
		}
	}
}
