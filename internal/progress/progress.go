// Package progress turns the coarse integer progress reported by printers into a
// smooth fractional estimate.
//
// Printers report progress as an integer percent (and remaining time in whole
// minutes). On a 12 hour print one percent takes over 7 minutes, so the value
// looks frozen. From (percent, remaining) we derive the printer's own estimate of
// the total print duration and advance progress with the wall clock between
// reports. The estimate re-anchors whenever the printer reports new values, is
// exponentially smoothed against noisy re-estimates, never goes backwards within
// a print and always stays within [percent, percent+1) of what the printer said.
package progress

import (
	"math"
	"time"
)

const (
	// Weight of a new total-duration estimate (0..1).
	smoothing = 0.3
	// Upper bound inside the current integer percent.
	maxFraction = 0.999
)

// Estimator tracks one printer. The zero value is ready to use.
type Estimator struct {
	lastPercent int
	lastRemain  int
	known       bool

	anchorValue float64   // estimated progress at anchorAt
	anchorAt    time.Time // when anchorValue was valid
	running     bool      // printing since anchorAt: only then does time advance progress
	totalSec    float64   // smoothed total print duration estimate, 0 = unknown
}

// Update feeds a report and returns the estimate at now plus the rate in percent
// per second (0 when progress is not advancing). remainMin < 0 means unknown.
func (e *Estimator) Update(now time.Time, printing bool, percent, remainMin int) (exact, rate float64) {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}

	// A new print (or a reset to 0) starts from scratch.
	if e.known && percent < e.lastPercent {
		*e = Estimator{}
	}

	if !e.known || percent != e.lastPercent || remainMin != e.lastRemain {
		current := e.at(now, percent)
		e.reanchor(now, percent, remainMin, current)
	}

	exact = e.at(now, percent)
	// Re-anchor at every update so a pause/resume only affects the time after it.
	e.anchorValue, e.anchorAt, e.running = exact, now, printing
	if printing && e.totalSec > 0 && percent < 100 {
		rate = 100 / e.totalSec
	}
	return exact, rate
}

func (e *Estimator) reanchor(now time.Time, percent, remainMin int, current float64) {
	remainSec := float64(remainMin) * 60
	var total float64
	switch {
	case remainMin < 0 || percent >= 100:
		total = 0
	case percent > 0:
		total = remainSec / (1 - float64(percent)/100)
	case remainSec > 0:
		total = remainSec // at 0% the remaining time is the total
	}
	if total > 0 {
		if e.totalSec == 0 {
			e.totalSec = total
		} else {
			e.totalSec = smoothing*total + (1-smoothing)*e.totalSec
		}
	}

	e.known = true
	e.lastPercent = percent
	e.lastRemain = remainMin
	// Continue from the current estimate instead of snapping back to the integer.
	e.anchorValue = math.Max(current, float64(percent))
	e.anchorAt = now
}

// at returns the estimate at now, clamped to the printer's integer percent.
func (e *Estimator) at(now time.Time, percent int) float64 {
	v := e.anchorValue
	if e.running && e.totalSec > 0 && !e.anchorAt.IsZero() {
		v += now.Sub(e.anchorAt).Seconds() / e.totalSec * 100
	}
	lo := float64(percent)
	hi := lo + maxFraction
	if percent >= 100 {
		return 100
	}
	return math.Min(math.Max(v, lo), hi)
}
