package logo

import "testing"

func TestRender(t *testing.T) {
	img := Render(64)
	if a := img.NRGBAAt(0, 0).A; a != 0 {
		t.Fatalf("corner alpha %d, want transparent", a)
	}
	// The middle of the tile, right of the F bar, above the c, is the tile blue.
	if c := img.NRGBAAt(51, 22); c.B < 0xf0 || c.R > 0x10 || c.A != 0xff {
		t.Fatalf("tile pixel %v, want blue", c)
	}
	// A point on the stem of the F is dark.
	if c := img.NRGBAAt(14, 52); c.R > 0x30 || c.A != 0xff {
		t.Fatalf("F pixel %v, want dark", c)
	}
}
