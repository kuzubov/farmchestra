package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// nightKey is the settings key of the night window.
const nightKey = "queue.night_window"

// NightWindow is when nobody is at the printers (local time, "HH:MM"). For a
// task marked "night" the queue proposes its long plates to start in this
// window and its short ones in the day, so that a long plate prints while
// nobody waits for it.
type NightWindow struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DefaultNight is the window until a person sets one.
var DefaultNight = NightWindow{From: "18:00", To: "07:00"}

func clockMinutes(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%w: a time is HH:MM, got %q", ErrInput, s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

func (w NightWindow) check() error {
	a, err := clockMinutes(w.From)
	if err != nil {
		return err
	}
	b, err := clockMinutes(w.To)
	if err != nil {
		return err
	}
	if a == b {
		return fmt.Errorf("%w: the night window needs a start and an end that differ", ErrInput)
	}
	return nil
}

// In tells whether t (local time) is in the window; it may run over midnight.
func (w NightWindow) In(t time.Time) bool {
	a, err1 := clockMinutes(w.From)
	b, err2 := clockMinutes(w.To)
	if err1 != nil || err2 != nil {
		return false
	}
	t = t.Local()
	m := t.Hour()*60 + t.Minute()
	if a < b {
		return m >= a && m < b
	}
	return m >= a || m < b
}

// Night returns the night window (the default until one is set).
func (q *Queue) Night(ctx context.Context) NightWindow {
	v, err := q.store.Setting(ctx, nightKey)
	if err != nil || v == "" {
		return DefaultNight
	}
	var w NightWindow
	if json.Unmarshal([]byte(v), &w) != nil || w.check() != nil {
		return DefaultNight
	}
	return w
}

// SetNight saves the night window.
func (q *Queue) SetNight(ctx context.Context, w NightWindow) error {
	if err := w.check(); err != nil {
		return err
	}
	b, _ := json.Marshal(w)
	if err := q.store.SetSetting(ctx, nightKey, string(b)); err != nil {
		return err
	}
	q.log.Info("night window set", "from", w.From, "to", w.To)
	return nil
}

// nightOrder orders the plates of one printer (indexes into d, durations in
// seconds) starting at free (seconds from now): a plate that starts in the
// night window is the longest left, one that starts in the day the shortest
// left, so the long ones are kept for the night.
func nightOrder(mine []int, dur func(i int) float64, free float64, now time.Time, night func(time.Time) bool) []int {
	left := append([]int(nil), mine...)
	out := make([]int, 0, len(mine))
	at := free
	for len(left) > 0 {
		dark := night(now.Add(time.Duration(at) * time.Second))
		best := 0
		for j := 1; j < len(left); j++ {
			a, b := dur(left[j]), dur(left[best])
			if (dark && a > b) || (!dark && a < b) {
				best = j
			}
		}
		i := left[best]
		left = append(left[:best], left[best+1:]...)
		out = append(out, i)
		at += dur(i)
	}
	return out
}
