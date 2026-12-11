package progress

import (
	"math"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestAdvancesBetweenReports(t *testing.T) {
	var e Estimator
	t0 := time.Unix(1000, 0)
	// 0%, 100 minutes left -> total 6000 s, 1% per 60 s
	v, rate := e.Update(t0, true, 0, 100)
	if v != 0 || !near(rate, 100.0/6000) {
		t.Fatalf("start: v=%v rate=%v", v, rate)
	}
	v, _ = e.Update(t0.Add(30*time.Second), true, 0, 100)
	if !near(v, 0.5) {
		t.Errorf("after 30 s: %v, want 0.5", v)
	}
}

func TestNoJumpBackOnRemainingTick(t *testing.T) {
	var e Estimator
	t0 := time.Unix(1000, 0)
	e.Update(t0, true, 0, 100)
	v1, _ := e.Update(t0.Add(40*time.Second), true, 0, 100)
	// The minute counter ticks while the percent is still 0: must not reset to 0.0.
	v2, _ := e.Update(t0.Add(41*time.Second), true, 0, 99)
	if v2 < v1 {
		t.Errorf("went backwards: %v -> %v", v1, v2)
	}
}

func TestClampedToReportedPercent(t *testing.T) {
	var e Estimator
	t0 := time.Unix(1000, 0)
	e.Update(t0, true, 10, 90)
	// Long silence: must not run past 10.999.
	v, _ := e.Update(t0.Add(time.Hour), true, 10, 90)
	if v >= 11 || v < 10.99 {
		t.Errorf("clamp: %v", v)
	}
	// Printer reports 12: estimate jumps up to at least 12.
	v, _ = e.Update(t0.Add(time.Hour+time.Second), true, 12, 88)
	if v < 12 || v >= 13 {
		t.Errorf("after jump: %v", v)
	}
}

func TestPausedDoesNotAdvance(t *testing.T) {
	var e Estimator
	t0 := time.Unix(1000, 0)
	e.Update(t0, true, 0, 100)
	v1, _ := e.Update(t0.Add(30*time.Second), false, 0, 100)
	v2, rate := e.Update(t0.Add(10*time.Minute), false, 0, 100)
	if !near(v1, v2) || rate != 0 {
		t.Errorf("paused: %v -> %v rate %v", v1, v2, rate)
	}
	// Resuming continues from the frozen value; time counts from the first
	// "printing" report on.
	resumed := t0.Add(10 * time.Minute)
	if v, _ := e.Update(resumed, true, 0, 100); !near(v, v2) {
		t.Errorf("resume report: %v, want %v", v, v2)
	}
	v3, _ := e.Update(resumed.Add(15*time.Second), true, 0, 100)
	if !near(v3, v2+0.25) {
		t.Errorf("after resume: %v, want %v", v3, v2+0.25)
	}
}

func TestNewPrintResets(t *testing.T) {
	var e Estimator
	t0 := time.Unix(1000, 0)
	e.Update(t0, true, 80, 20)
	v, _ := e.Update(t0.Add(time.Second), true, 0, 50)
	if v >= 1 {
		t.Errorf("new print must restart near 0: %v", v)
	}
	if v, _ := e.Update(t0.Add(2*time.Second), false, 100, 0); v != 100 {
		t.Errorf("finished: %v", v)
	}
}
