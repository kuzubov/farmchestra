package projects

import (
	"os"
	"testing"
)

// TestColourCheckLocalFiles compares the filaments per layer of real print
// files: FARM_COLOURS="got;want[;got;want...]" (sliced 3MF or G-code).
func TestColourCheckLocalFiles(t *testing.T) {
	v := os.Getenv("FARM_COLOURS")
	if v == "" {
		t.Skip("FARM_COLOURS not set")
	}
	l := splitList(v)
	for i := 0; i+1 < len(l); i += 2 {
		g, err := printColours(l[i], 0)
		if err != nil {
			t.Fatal(err)
		}
		w, err := printColours(l[i+1], 0)
		if err != nil {
			t.Fatal(err)
		}
		diff, ok := compareColours(g, w)
		t.Logf("%s vs %s: comparable=%v diff=%q", l[i], l[i+1], ok, diff)
	}
}
