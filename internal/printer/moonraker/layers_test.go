package moonraker

import (
	"strings"
	"testing"
)

func TestLayerStarts(t *testing.T) {
	long := "; thumbnail " + strings.Repeat("A", 200000) + "\n"
	g := "; header\n" + long + "G28\n;LAYER_CHANGE\n;Z:0.2\nG1 X1 E1\nG1 Z0.6\nG1 Z0.2\n;LAYER_CHANGE\n;Z:0.4\nG1 X2 E1\n; CHANGE_LAYER\nG1 X3 E1\n"
	starts, err := readLayerStarts(strings.NewReader(g))
	if err != nil || len(starts) != 3 {
		t.Fatalf("starts %v %v", starts, err)
	}
	if want := int64(strings.Index(g, ";LAYER_CHANGE")); starts[0] != want {
		t.Fatalf("first at %d, want %d", starts[0], want)
	}
	// Z hops inside a layer do not count; the position decides.
	hop := int64(strings.Index(g, "G1 Z0.6"))
	for pos, want := range map[int64]int{0: 0, starts[0]: 1, hop: 1, starts[1] - 1: 1, starts[1]: 2, starts[2] + 5: 3} {
		if got := layerAt(starts, pos); got != want {
			t.Errorf("layer at %d = %d, want %d", pos, got, want)
		}
	}
}
