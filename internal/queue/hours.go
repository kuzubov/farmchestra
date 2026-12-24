package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// The hours of the farm. A print can only be started while a person is there
// to clear the bed (WorkHours, none set = always), and a series marked "quiet"
// must not print in the quiet hours (noise).

const (
	hoursKey = "queue.work_hours"
	quietKey = "queue.quiet_hours"
)

// spareTime is what the plan keeps free before people leave and before the
// quiet hours: a print may take longer than the slicer says.
const spareTime = 15 * time.Minute

// DefaultQuiet are the quiet hours until a person sets them.
var DefaultQuiet = NightWindow{From: "22:00", To: "07:00"}

// WorkHours are the hours with a person at the printers, for every day of the
// week from Monday; a day has one or more spans (a break splits it) or none.
// A span ends the same day; "00:00" as its end is midnight.
type WorkHours struct {
	Days [7][]NightWindow `json:"days"`
}

// FarmHours are both settings; Work is nil when no hours are set.
type FarmHours struct {
	Work  *WorkHours  `json:"work"`
	Quiet NightWindow `json:"quiet"`
}

func (w *WorkHours) check() error {
	open := false
	for _, day := range w.Days {
		last := -1
		for _, sp := range day {
			a, b, err := spanMinutes(sp)
			if err != nil {
				return err
			}
			if a >= b || a < last {
				return fmt.Errorf("%w: the hours of a day must follow each other, got %s-%s", ErrInput, sp.From, sp.To)
			}
			if b-a < 30 {
				return fmt.Errorf("%w: working hours last at least 30 minutes, got %s-%s", ErrInput, sp.From, sp.To)
			}
			last, open = b, true
		}
	}
	if !open {
		return fmt.Errorf("%w: at least one day needs working hours", ErrInput)
	}
	return nil
}

func spanMinutes(sp NightWindow) (from, to int, err error) {
	if from, err = clockMinutes(sp.From); err != nil {
		return
	}
	if to, err = clockMinutes(sp.To); to == 0 {
		to = 24 * 60
	}
	return
}

// Hours returns the working and quiet hours.
func (q *Queue) Hours(ctx context.Context) FarmHours {
	out := FarmHours{Quiet: DefaultQuiet}
	if v, err := q.store.Setting(ctx, hoursKey); err == nil && v != "" {
		var w WorkHours
		if json.Unmarshal([]byte(v), &w) == nil && w.check() == nil {
			out.Work = &w
		}
	}
	if v, err := q.store.Setting(ctx, quietKey); err == nil && v != "" {
		var w NightWindow
		if json.Unmarshal([]byte(v), &w) == nil && w.check() == nil {
			out.Quiet = w
		}
	}
	return out
}

// SetHours saves the working hours (nil = a person is always there) and the quiet hours.
func (q *Queue) SetHours(ctx context.Context, h FarmHours) error {
	work := ""
	if h.Work != nil {
		if err := h.Work.check(); err != nil {
			return err
		}
		b, _ := json.Marshal(h.Work)
		work = string(b)
	}
	if err := h.Quiet.check(); err != nil {
		return err
	}
	quiet, _ := json.Marshal(h.Quiet)
	if err := q.store.SetSetting(ctx, hoursKey, work); err != nil {
		return err
	}
	if err := q.store.SetSetting(ctx, quietKey, string(quiet)); err != nil {
		return err
	}
	q.log.Info("farm hours set", "work", work, "quiet", string(quiet))
	return nil
}

// calendar tells when a print may start. The zero value: at any time.
type calendar struct {
	work  *WorkHours
	quiet *NightWindow // no printing in it
}

func (h FarmHours) calendar(quiet bool) calendar {
	c := calendar{work: h.Work}
	if quiet {
		c.quiet = &h.Quiet
	}
	return c
}

func (c calendar) set() bool { return c.work != nil || c.quiet != nil }

func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 } // Monday = 0

// atClock is the time of a day, in minutes from its midnight.
func atClock(day time.Time, minutes int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, minutes, 0, 0, day.Location())
}

// open is the first time from t on when a person can start a print: not in
// the last minutes before they leave.
func (c calendar) open(t time.Time) time.Time {
	if c.work == nil {
		return t
	}
	t = t.Local()
	for d := 0; d <= 7; d++ {
		day := time.Date(t.Year(), t.Month(), t.Day()+d, 0, 0, 0, 0, t.Location())
		for _, sp := range c.work.Days[weekday(day)] {
			from, to, _ := spanMinutes(sp)
			if a := atClock(day, from); a.After(t) {
				return a
			}
			if atClock(day, to).Add(-spareTime).After(t) {
				return t
			}
		}
	}
	return t
}

// nextClock is the next time after t the clock shows w.
func nextClock(t time.Time, w string) time.Time {
	m, _ := clockMinutes(w)
	t = t.Local()
	if a := atClock(t, m); a.After(t) {
		return a
	}
	return atClock(t.AddDate(0, 0, 1), m)
}

// quietAt is when the quiet hours stop a print that starts at t: t itself
// inside them.
func (c calendar) quietAt(t time.Time) time.Time {
	if c.quiet.In(t) {
		return t
	}
	return nextClock(t, c.quiet.From)
}

// start is the first time from t on when a print of this length may start.
// here: a person is there at t whatever the hours say. false = it never fits
// between the quiet hours.
func (c calendar) start(t time.Time, dur time.Duration, here bool) (time.Time, bool) {
	for range 1000 {
		if !here {
			t = c.open(t)
		}
		if c.quiet == nil {
			return t, true
		}
		at := c.quietAt(t)
		if t.Before(at) && !t.Add(dur+spareTime).After(at) {
			return t, true
		}
		t, here = nextClock(at, c.quiet.To), false
	}
	return t, false
}
