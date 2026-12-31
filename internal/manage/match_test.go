package manage

import "testing"

func TestUseDistance(t *testing.T) {
	for _, c := range []struct {
		line, used string
		want       bool
	}{
		{"#FFFFFF", "#F0F0F0", true},
		{"#FFFFFF", "#F5F5DC", true},  // ivory is a white
		{"#FFFFFF", "#F7CED7", false}, // pale pink
		{"#FFFFFF", "#A4DBE8", false}, // pale blue
		{"#F7CED7", "#FFFFFF", false},
		{"#000000", "#161616", true},
		{"#000000", "#2B2B2B", true},
		{"#B9E972", "#C2E189", true},  // two light greens
		{"#DDCDAC", "#F7CED7", false}, // beige and pale pink
		{"#DDCDAC", "#D6BF92", true},  // two beiges
		{"#FFFFFF", "#808080", false}, // too far
		{"#FFFFFF", "", false},
		{"#FFFFFF", "FFFFFF80", false}, // clear is not white
		{"#FF000080", "#FF0000", false},
		{"#8E8E8E80", "#8F8F8F80", true}, // two transparent greys
	} {
		if _, got := useDistance(c.line, c.used); got != c.want {
			t.Errorf("%s used from %s: %v", c.used, c.line, got)
		}
	}
}
