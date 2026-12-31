package colorlab

import "testing"

func TestSeeThrough(t *testing.T) {
	for in, want := range map[string]string{
		"#ff0000": "#FF0000", "FF0000FF": "#FF0000", "FF000080": "#FF000080", "#8E8E8E22": "#8E8E8E80",
		"00000000": "#FFFFFF80", "000000FF": "#000000", "FFFFFF00": "#FFFFFF80", "red": "", "FF00": "", "GG000080": "",
	} {
		if got := Hex(in); got != want {
			t.Errorf("Hex(%q) = %q, want %q", in, got, want)
		}
	}
	if d := Distance("#FF0000", "#FF000080"); d < 50 {
		t.Errorf("red and transparent red are %v apart: must never match", d)
	}
	if d := Distance("#FF000080", "FF000080"); d != 0 {
		t.Errorf("one transparent red with itself: %v", d)
	}
	if Distance("#FF0000", "#FF000080") >= Distance("#FF0000", "#0000FF80") {
		t.Error("the nearest tint must stay the nearest")
	}
	if Text("8E8E8E80") != "#8E8E8E transparent" || Text("8E8E8E") != "#8E8E8E" || Solid("") != "" {
		t.Error("text or solid")
	}
}
