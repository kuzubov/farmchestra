package store

import (
	"math"
	"testing"
)

func TestSplitFeeds(t *testing.T) {
	for _, c := range []struct {
		from       []float64
		end, grams float64
		want       []float64
	}{
		{[]float64{0}, 100, 50, []float64{50}},
		{[]float64{0, 40}, 100, 200, []float64{80, 120}},
		{[]float64{0, 40, 40}, 100, 100, []float64{40, 0, 60}},
		{[]float64{0, 25}, 50, 100, []float64{50, 50}},  // stopped half way
		{[]float64{0, 60}, 50, 100, []float64{100, 0}},  // the change was after the last progress known
		{[]float64{0, 40}, 100, -1, []float64{-1, -1}},  // unknown
		{[]float64{0, 0}, 0, 3, []float64{3, 0}},        // stopped at once
		{[]float64{5, 50}, 100, 100, []float64{50, 50}}, // the first part starts with the print
	} {
		got := splitFeeds(c.from, c.end, c.grams)
		for i := range c.want {
			if math.Abs(got[i]-c.want[i]) > 0.001 {
				t.Errorf("split(%v, %v, %v) = %v, want %v", c.from, c.end, c.grams, got, c.want)
				break
			}
		}
	}
}
