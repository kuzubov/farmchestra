package queue

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/store"
)

func TestScrap(t *testing.T) {
	own := func(pieces, good int) store.SerialPrint {
		return store.SerialPrint{Pieces: pieces, Good: good, ProjectID: 5, Path: "slicer/50mm/a.3mf"}
	}
	mixed := store.SerialPrint{Pieces: 9, Good: 6, ProjectID: 90, Path: "slicer/mix.3mf", Kinds: []store.JobKind{
		{ProjectID: 5, Variant: "50mm", Pieces: 4, Good: 2}, {ProjectID: 6, Pieces: 5, Good: 4}}}
	other := store.SerialPrint{Pieces: 10, Good: 0, ProjectID: 5, Path: "slicer/a.3mf"} // the main variant
	for _, c := range []struct {
		name                string
		prints              []store.SerialPrint
		n, pieces, bad, pct int // pct -1 = nothing to tell
	}{
		{"none", nil, 0, 0, 0, -1},
		{"few prints", []store.SerialPrint{own(20, 10), own(20, 20)}, 2, 40, 10, -1},
		{"few pieces", []store.SerialPrint{own(3, 3), own(3, 3), own(3, 2)}, 3, 9, 1, -1},
		{"rounded up", []store.SerialPrint{own(10, 10), own(10, 9), own(10, 10)}, 3, 30, 1, 4},
		{"all good", []store.SerialPrint{own(10, 10), own(10, 10), own(10, 10)}, 3, 30, 0, 0},
		{"mixed and other variants", []store.SerialPrint{mixed, other, own(4, 4), own(4, 4)}, 3, 12, 2, 17},
		{"no more than allowed", []store.SerialPrint{own(5, 0), own(5, 0), own(5, 0)}, 3, 15, 15, maxSpare},
	} {
		s := scrapOf(c.prints, 5, "50mm")
		pct := -1
		if s.Spare != nil {
			pct = *s.Spare
		}
		if s.Prints != c.n || s.Pieces != c.pieces || s.Bad != c.bad || pct != c.pct {
			t.Errorf("%s: %+v, spare %d", c.name, *s, pct)
		}
	}
	// Only the newest prints count.
	var many []store.SerialPrint
	for range scrapPrints {
		many = append(many, own(10, 10))
	}
	if s := scrapOf(append(many, own(10, 0)), 5, "50mm"); s.Prints != scrapPrints || s.Bad != 0 {
		t.Errorf("old prints counted: %+v", *s)
	}
}
