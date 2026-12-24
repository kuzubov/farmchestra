package projects

import (
	"slices"
	"testing"
)

func TestRemapTriangle(t *testing.T) {
	to := map[int]int{1: 3, 2: 1, 3: 2, 4: 18}
	for in, want := range map[string]string{"4": "0C", "8": "4", "0C": "8", "1C": "0FC", "0": "0",
		// split on one side: two children, 1 and 2, read from the end.
		"841": "40C1"} {
		got, err := remapTriangle(in, to)
		if err != nil || got != want {
			t.Errorf("%s: got %s, %v, want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "x", "1", "44"} {
		if got, err := remapTriangle(bad, to); err == nil {
			t.Errorf("%q was accepted: %s", bad, got)
		}
	}
	// There and back.
	back := map[int]int{3: 1, 1: 2, 2: 3, 18: 4}
	for _, s := range []string{"841", "1C0C843", "0"} {
		a, err := remapTriangle(s, to)
		if err != nil {
			t.Fatal(s, err)
		}
		if b, _ := remapTriangle(a, back); b != s {
			t.Errorf("%s -> %s -> %s", s, a, b)
		}
	}
}

func TestSetOf(t *testing.T) {
	for _, c := range []struct{ in, want, less []int }{
		{[]int{10, 10, 20}, []int{1, 1, 2}, []int{1, 1, 1}},
		{[]int{10, 15}, []int{2, 3}, []int{1, 2}},
		{[]int{7, 7}, []int{1, 1}, nil},
		{[]int{10, 11, 100}, []int{1, 1, 10}, []int{1, 1, 5}},
	} {
		if got := setOf(c.in); !slices.Equal(got, c.want) {
			t.Errorf("set of %v: %v, want %v", c.in, got, c.want)
		}
		if got := smallerSet(c.want); !slices.Equal(got, c.less) {
			t.Errorf("smaller than %v: %v, want %v", c.want, got, c.less)
		}
	}
}
