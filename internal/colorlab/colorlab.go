// Package colorlab compares filament colours as people see them: CIE76
// delta E in CIELAB (about 2 = barely visible, 5 = the same colour to most
// people, 15 = another shade of it).
package colorlab

import (
	"math"
	"strconv"
	"strings"
)

// Hex normalizes "#rrggbb", "rrggbbaa" and similar to "#RRGGBB" ("" when it
// is no colour).
func Hex(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 8 {
		s = s[:6]
	}
	if len(s) != 6 {
		return ""
	}
	if _, err := strconv.ParseUint(s, 16, 32); err != nil {
		return ""
	}
	return "#" + strings.ToUpper(s)
}

// Distance is delta E between two colours (math.MaxFloat64 when one is no
// colour).
func Distance(a, b string) float64 {
	ra, ga, ba, ok1 := rgb(a)
	rb, gb, bb, ok2 := rgb(b)
	if !ok1 || !ok2 {
		return math.MaxFloat64
	}
	l1, a1, b1 := lab(ra, ga, ba)
	l2, a2, b2 := lab(rb, gb, bb)
	dl, da, db := l1-l2, a1-a2, b1-b2
	return math.Sqrt(dl*dl + da*da + db*db)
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
	h := Hex(s)
	if h == "" {
		return 0, 0, 0, false
	}
	v, _ := strconv.ParseUint(h[1:], 16, 32)
	return int(v >> 16 & 0xFF), int(v >> 8 & 0xFF), int(v & 0xFF), true
}
