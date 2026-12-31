// Package colorlab compares filament colours as people see them: CIE76
// delta E in CIELAB (about 2 = barely visible, 5 = the same colour to most
// people, 15 = another shade of it).
package colorlab

import (
	"math"
	"strconv"
	"strings"
)

// clear ends the colour of a see-through filament: "#FF000080" is transparent
// red, "#FF0000" plain red. Bambu Lab writes them so too (chips, slots,
// projects), and 00000000 for a filament that is clear, with no tint.
const clear = "80"

// apart is what Distance adds between a see-through and a solid filament:
// more than any limit within which two colours count as alike.
const apart = 100

// Hex normalizes "#rrggbb", "rrggbbaa" and similar to "#RRGGBB", or to
// "#RRGGBB80" when the filament is see-through ("" when it is no colour).
func Hex(s string) string {
	s = strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	if len(s) != 6 && len(s) != 8 {
		return ""
	}
	if _, err := strconv.ParseUint(s, 16, 32); err != nil {
		return ""
	}
	switch {
	case len(s) == 6 || s[6:] == "FF":
		return "#" + s[:6]
	case s == "00000000":
		return "#FFFFFF" + clear
	}
	return "#" + s[:6] + clear
}

// Code is Hex without the "#", as printers write colours.
func Code(s string) string { return strings.TrimPrefix(Hex(s), "#") }

// SeeThrough tells whether a colour is one of a see-through filament.
func SeeThrough(s string) bool { return len(Hex(s)) == 9 }

// Solid is the colour (or tint) alone, "#RRGGBB", without the see-through mark.
func Solid(s string) string {
	h := Hex(s)
	return h[:min(len(h), 7)]
}

// Text is a colour in a message: "#FF0000", "#FF0000 transparent".
func Text(s string) string {
	if SeeThrough(s) {
		return Solid(s) + " transparent"
	}
	return Hex(s)
}

// Distance is delta E between two colours (math.MaxFloat64 when one is no
// colour). A see-through and a solid filament are never alike, but the nearest
// of several still is the one with the nearest tint.
func Distance(a, b string) float64 {
	ra, ga, ba, ok1 := rgb(a)
	rb, gb, bb, ok2 := rgb(b)
	if !ok1 || !ok2 {
		return math.MaxFloat64
	}
	l1, a1, b1 := lab(ra, ga, ba)
	l2, a2, b2 := lab(rb, gb, bb)
	dl, da, db := l1-l2, a1-a2, b1-b2
	d := math.Sqrt(dl*dl + da*da + db*db)
	if SeeThrough(a) != SeeThrough(b) {
		d += apart
	}
	return d
}

// Chroma is how strongly coloured a colour is: 0 for white, greys and black,
// up to about 9 for whites and blacks with a tint, 16 for a pale pink.
func Chroma(s string) float64 {
	r, g, b, ok := rgb(s)
	if !ok {
		return 0
	}
	_, x, y := lab(r, g, b)
	return math.Hypot(x, y)
}

// HueApart is the angle between the hues of two colours, 0 to 180 degrees
// (says nothing when one of them has next to no Chroma).
func HueApart(a, b string) float64 {
	hue := func(s string) float64 {
		r, g, b, _ := rgb(s)
		_, x, y := lab(r, g, b)
		return math.Atan2(y, x) * 180 / math.Pi
	}
	d := math.Abs(hue(a) - hue(b))
	return min(d, 360-d)
}

// lab converts an sRGB colour to CIELAB (D65 white).
func lab(r, g, b int) (float64, float64, float64) {
	lin := func(c int) float64 {
		v := float64(c) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	R, G, B := lin(r), lin(g), lin(b)
	x := (0.4124*R + 0.3576*G + 0.1805*B) / 0.95047
	y := 0.2126*R + 0.7152*G + 0.0722*B
	z := (0.0193*R + 0.1192*G + 0.9505*B) / 1.08883
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (24389.0/27*t + 16) / 116
	}
	fx, fy, fz := f(x), f(y), f(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

func rgb(s string) (int, int, int, bool) {
	h := Solid(s)
	if h == "" {
		return 0, 0, 0, false
	}
	v, _ := strconv.ParseUint(h[1:], 16, 32)
	return int(v >> 16 & 0xFF), int(v >> 8 & 0xFF), int(v & 0xFF), true
}
