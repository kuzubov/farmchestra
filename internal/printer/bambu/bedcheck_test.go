package bambu

import "testing"

// Commands as an H2D and an H2S reported them while they looked at the bed.
func TestReadBedVerdict(t *testing.T) {
	for _, c := range []struct {
		command, param string
		found, ok      bool
	}{
		{"gcode_line", "M972 S26 P1 C0 I0 T30000\n", false, true},
		{"gcode_line", "M972 S26 P1 C0 I1 T30000\n", true, true},
		{"gcode_line", "M972 S36 P1 C0 I0 T30000\n", false, true},
		// The farm's own command and the pictures on the way say nothing yet.
		{"gcode_line", "G28 X T300\nG150.3 F18000\nM400 P200\nM972 S26 P0 C0\nM400\n", false, false},
		{"gcode_line", "M972 S26 P2 C0 I1 T30000\n", false, false},
		{"gcode_line", "G91\nG380 S2 Z-20.000 F900\nM972 S26 P2 T30000\n\n", false, false},
		{"gcode_line", "\n      G150.3 F18000\n      M400\n      M972 S35 P1 C0 T30000\n", false, false},
		{"push_status", "M972 S26 P1 C0 I1 T30000\n", false, false},
	} {
		found, ok := readBedVerdict(map[string]any{"print": map[string]any{"command": c.command, "param": c.param}})
		if found != c.found || ok != c.ok {
			t.Errorf("%s %q: found %v ok %v, want %v %v", c.command, c.param, found, ok, c.found, c.ok)
		}
	}
	if _, ok := readBedVerdict(map[string]any{"system": map[string]any{}}); ok {
		t.Error("a report without a command gave a verdict")
	}
}
