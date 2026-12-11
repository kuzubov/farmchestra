package projects

import (
	"strings"
	"testing"
)

func TestCountChanges(t *testing.T) {
	g := strings.Join([]string{
		"T1001 O0", // printer code, not a filament
		"M620 S0A H-1",
		"T0 H-1", // first load
		"T0 H-1", // same filament
		"G1 X1 ; T1 in a comment",
		"T1 H-1", // 1
		"T0",     // 2
		"T1;x",   // 3
		"T255",   // unload, not a filament
		"T65535",
		"T0", // 4
		"TIMELAPSE_TAKE_FRAME",
	}, "\n")
	if n := countChanges(strings.NewReader(g)); n != 4 {
		t.Errorf("changes = %d, want 4", n)
	}
}
