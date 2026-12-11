package jobs

import (
	"math"
	"testing"

	"github.com/kuzubov/farmchestra/internal/store"
)

func TestUsedFilament(t *testing.T) {
	fs := []store.JobFilament{
		{Filament: 1, EstG: 30, EstM: 10},
		{Filament: 2, EstG: 6, EstM: 2},
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

	// The printer fed 13.2 m: split 10:2, grams by each filament's g/m.
	got := usedFilament(fs, "finished", 13.2, 100)
	if !near(got[0].UsedM, 11) || !near(got[0].UsedG, 33) || !near(got[1].UsedM, 2.2) || !near(got[1].UsedG, 6.6) ||
		got[0].UsedSource != store.UsedPrinter {
		t.Errorf("printer report: %+v", got)
	}
	// No report: the slicer's estimate.
	got = usedFilament(fs, "finished", -1, 100)
	if got[0].UsedG != 30 || got[1].UsedM != 2 || got[0].UsedSource != store.UsedSlicer {
		t.Errorf("slicer: %+v", got)
	}
	// Stopped at 40 %: the estimate times the progress.
	got = usedFilament(fs, "canceled", -1, 40)
	if !near(got[0].UsedG, 12) || got[0].UsedSource != store.UsedSlicerPartial {
		t.Errorf("stopped: %+v", got)
	}
	// Outcome unknown: nothing is claimed.
	got = usedFilament(fs, "unknown", -1, -1)
	if got[0].UsedG != -1 || got[0].UsedSource != "" {
		t.Errorf("unknown: %+v", got)
	}
}
