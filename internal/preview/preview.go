// Package preview draws the picture a printer shows on its screen for a
// print: every extrusion of the G-code in the colour of the filament it is
// printed with (the spools loaded in the printer, not the slicer project's
// colours), seen from the front left. Colour changes by height show too.
//
// Bambu printers show Metadata/plate_N_small.png of the .gcode.3mf (tested on
// the A2L: a 512x512 picture is taken); Creality K2 (Klipper) shows the first
// "; thumbnail begin WxH len" PNG block of the G-code.
package preview

import (
	"bufio"
	"image"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
)

// Seg is one extrusion move.
type Seg struct {
	X0, Y0, X1, Y1, Z float64
	Tool              int  // filament index, 0-based
	Wall              bool // part of a wall: shaded by the side it faces
}

// maxTools: tool numbers from here on are not filaments (Bambu T255, T1000,
// T65535 are unload and special commands).
const maxTools = 64

// Parse reads the extrusion moves of a G-code. Moves before the first layer
// (start G-code, purge lines), the prime/wipe tower and custom G-code are left
// out: the picture shows the parts.
func Parse(r io.Reader) ([]Seg, error) {
	var segs []Seg
	var x, y, z, eAbs float64
	tool, relE, started, skip, wall := 0, true, false, false, false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, ";") {
			c := strings.TrimSpace(strings.TrimLeft(line, ";"))
			switch {
			case c == "CHANGE_LAYER" || c == "LAYER_CHANGE":
				started = true
			case strings.HasPrefix(c, "FEATURE:") || strings.HasPrefix(c, "TYPE:"):
				f := strings.ToLower(strings.TrimSpace(c[strings.Index(c, ":")+1:]))
				skip = strings.Contains(f, "tower") || strings.Contains(f, "wipe") || f == "custom"
				wall = strings.Contains(f, "wall") || strings.Contains(f, "perimeter")
			}
			continue
		}
		if i := strings.IndexByte(line, ';'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		cmd := strings.ToUpper(fields[0])
		switch {
		case cmd == "M83":
			relE = true
		case cmd == "M82":
			relE = false
		case cmd == "G92":
			for _, f := range fields[1:] {
				if v, ok := param(f, 'E'); ok {
					eAbs = v
				}
			}
		case cmd == "M620": // Bambu: "M620 S<n>A" loads filament n next
			for _, f := range fields[1:] {
				if len(f) > 1 && (f[0] == 'S' || f[0] == 's') {
					if n, err := strconv.Atoi(strings.TrimRight(f[1:], "Aa")); err == nil && n >= 0 && n < maxTools {
						tool = n
					}
				}
			}
		case len(cmd) > 1 && cmd[0] == 'T':
			if n, err := strconv.Atoi(cmd[1:]); err == nil && n >= 0 && n < maxTools {
				tool = n
			}
		case cmd == "G0" || cmd == "G1" || cmd == "G2" || cmd == "G3":
			nx, ny, nz, de, ci, cj := x, y, z, 0.0, 0.0, 0.0
			for _, f := range fields[1:] {
				if len(f) < 2 {
					continue
				}
				v, err := strconv.ParseFloat(f[1:], 64)
				if err != nil {
					continue
				}
				switch f[0] {
				case 'X', 'x':
					nx = v
				case 'Y', 'y':
					ny = v
				case 'Z', 'z':
					nz = v
				case 'I', 'i':
					ci = v
				case 'J', 'j':
					cj = v
				case 'E', 'e':
					if relE {
						de = v
					} else {
						de = v - eAbs
						eAbs = v
					}
				}
			}
			if started && !skip && de > 0 && (nx != x || ny != y || cmd == "G2" || cmd == "G3") {
				if (cmd == "G2" || cmd == "G3") && (ci != 0 || cj != 0) {
					segs = arc(segs, Seg{X0: x, Y0: y, X1: nx, Y1: ny, Z: nz, Tool: tool, Wall: wall}, x+ci, y+cj, cmd == "G3")
				} else {
					segs = append(segs, Seg{X0: x, Y0: y, X1: nx, Y1: ny, Z: nz, Tool: tool, Wall: wall})
				}
			}
			x, y, z = nx, ny, nz
		}
	}
	return segs, sc.Err()
}

// arc adds an arc move (G2 clockwise, G3 counter-clockwise, centre cx, cy)
// as short straight pieces. Start and end at the same point is a full circle.
func arc(segs []Seg, s Seg, cx, cy float64, ccw bool) []Seg {
	r := math.Hypot(s.X0-cx, s.Y0-cy)
	a0 := math.Atan2(s.Y0-cy, s.X0-cx)
	a1 := math.Atan2(s.Y1-cy, s.X1-cx)
	sweep := a1 - a0
	if ccw {
		for sweep <= 0 {
			sweep += 2 * math.Pi
		}
	} else {
		for sweep >= 0 {
			sweep -= 2 * math.Pi
		}
	}
	n := int(math.Ceil(math.Max(math.Abs(sweep)/(math.Pi/24), math.Abs(sweep)*r/2)))
	n = min(max(n, 1), 720)
	px, py := s.X0, s.Y0
	for i := 1; i <= n; i++ {
		x, y := s.X1, s.Y1
		if i < n {
			a := a0 + sweep*float64(i)/float64(n)
			x, y = cx+r*math.Cos(a), cy+r*math.Sin(a)
		}
		p := s
		p.X0, p.Y0, p.X1, p.Y1 = px, py, x, y
		segs = append(segs, p)
		px, py = x, y
	}
	return segs
}

func param(f string, key byte) (float64, bool) {
	if len(f) < 2 || (f[0] != key && f[0] != key+32) {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[1:], 64)
	return v, err == nil
}

// Grey is the colour of a filament whose colour is unknown.
var Grey = color.RGBA{0x9a, 0x9a, 0x9a, 0xff}

// supersample: the picture is drawn this many times larger and scaled down,
// which smooths the edges.
const supersample = 3

// Render draws the moves as a size x size picture with a transparent
// background. colors[i] is the colour of filament i; missing ones are grey.
func Render(segs []Seg, colors []color.RGBA, size int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	if len(segs) == 0 || size <= 0 {
		return out
	}
	// Isometric view from the front left: turn -45 degrees about Z, tilt 35.
	a, t := -math.Pi/4, 35*math.Pi/180
	ca, sa, ct, st := math.Cos(a), math.Sin(a), math.Cos(t), math.Sin(t)
	type pt struct{ u, v, d float64 }
	proj := func(x, y, z float64) pt {
		rx := x*ca - y*sa
		ry := x*sa + y*ca
		return pt{rx, -(ry*st + z*ct), ry*ct - z*st} // d: bigger is farther
	}
	type mark struct {
		a, b  pt
		color color.RGBA
	}
	marks := make([]mark, 0, len(segs))
	umin, umax, vmin, vmax := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, s := range segs {
		p0, p1 := proj(s.X0, s.Y0, s.Z), proj(s.X1, s.Y1, s.Z)
		umin, umax = math.Min(umin, math.Min(p0.u, p1.u)), math.Max(umax, math.Max(p0.u, p1.u))
		vmin, vmax = math.Min(vmin, math.Min(p0.v, p1.v)), math.Max(vmax, math.Max(p0.v, p1.v))
		c := Grey
		if s.Tool < len(colors) && colors[s.Tool].A != 0 {
			c = colors[s.Tool]
		}
		f := 1.0    // tops
		if s.Wall { // side faces: the left ones lighter than the front ones
			dx, dy := s.X1-s.X0, s.Y1-s.Y0
			n := math.Hypot(dx, dy)
			f = 0.62 + 0.28*math.Abs(dy)/n
		}
		c = shade(c, f)
		marks = append(marks, mark{p0, p1, c})
	}

	big := size * supersample
	pad := 0.06 * float64(big)
	span := math.Max(umax-umin, vmax-vmin)
	if span <= 0 {
		span = 1
	}
	k := (float64(big) - 2*pad) / span
	ou := (float64(big)-(umax-umin)*k)/2 - umin*k
	ov := (float64(big)-(vmax-vmin)*k)/2 - vmin*k
	half := math.Max(0.5, 0.45*k/2) // half the line width: about 0.45 mm
	canvas := image.NewRGBA(image.Rect(0, 0, big, big))
	// Depth per pixel: a move hides what lies behind it at that pixel only.
	// Sorting whole moves by depth fails for long ones (the infill lines of a
	// wide bottom were drawn over the nearer walls of a dish).
	depth := make([]float32, big*big)
	for i := range depth {
		depth[i] = float32(math.Inf(1))
	}
	for _, m := range marks {
		thickLine(canvas, depth, m.a.u*k+ou, m.a.v*k+ov, m.a.d, m.b.u*k+ou, m.b.v*k+ov, m.b.d, half, m.color)
	}
	downscale(out, canvas, supersample)
	return out
}

// shade gives a face its light: f is 1 for tops and down to 0.62 for the
// darkest walls. It works on perceived lightness (OKLab L): hue and
// saturation stay. The ends of the lightness range are squeezed first (like
// TV black and white levels): black is lifted to a dark grey, which leaves
// room for shadow (pure black walls would show as one flat shape on the
// printers' dark screens), white is toned down a little. Middle colours keep
// their own lightness. Walls are then darker by the same steps for every
// colour, so all colours show the same relief.
func shade(c color.RGBA, f float64) color.RGBA {
	l := lightness(c)
	switch {
	case l < darkKnee:
		l = minL + l*(darkKnee-minL)/darkKnee
	case l > lightKnee:
		l = lightKnee + (l-lightKnee)*(maxL-lightKnee)/(1-lightKnee)
	}
	if f < 1 {
		l += wallDark + (f-0.62)/0.28*(wallLight-wallDark)
	}
	return withLightness(c, math.Min(1, math.Max(0, l)))
}

// Lightness levels (OKLab L, 0 black .. 1 white): below darkKnee colours are
// lifted so black becomes minL, above lightKnee toned down so white becomes
// maxL; walls are darker by wallLight (lightest) .. wallDark (darkest).
const (
	minL      = 0.36
	darkKnee  = 0.55
	lightKnee = 0.90
	maxL      = 0.95
	wallDark  = -0.20
	wallLight = -0.08
)

func toLinear(v uint8) float64 {
	x := float64(v) / 255
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

func fromLinear(x float64) uint8 {
	if x <= 0.0031308 {
		x *= 12.92
	} else {
		x = 1.055*math.Pow(x, 1/2.4) - 0.055
	}
	return uint8(math.Round(math.Min(1, math.Max(0, x)) * 255))
}

// lightness is the perceived lightness of a colour: OKLab L, 0 black .. 1 white.
func lightness(c color.RGBA) float64 {
	return okL(toLinear(c.R), toLinear(c.G), toLinear(c.B))
}

func okL(r, g, b float64) float64 {
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return 0.2104542553*l + 0.7936177850*m - 0.0040720468*s
}

// withLightness gives c the lightness l by mixing it with black (darker) or
// white (lighter) in linear light: the hue stays and the colour is always one
// the screen can show.
func withLightness(c color.RGBA, l float64) color.RGBA {
	r, g, b := toLinear(c.R), toLinear(c.G), toLinear(c.B)
	cur := okL(r, g, b)
	if l <= cur {
		if cur <= 0 {
			return color.RGBA{0, 0, 0, c.A}
		}
		k := math.Pow(l/cur, 3) // L of k*colour is cbrt(k) * L
		return color.RGBA{fromLinear(r * k), fromLinear(g * k), fromLinear(b * k), c.A}
	}
	lo, hi := 0.0, 1.0 // share of white mixed in
	for i := 0; i < 24; i++ {
		t := (lo + hi) / 2
		if okL(r+(1-r)*t, g+(1-g)*t, b+(1-b)*t) < l {
			lo = t
		} else {
			hi = t
		}
	}
	t := (lo + hi) / 2
	return color.RGBA{fromLinear(r + (1-r)*t), fromLinear(g + (1-g)*t), fromLinear(b + (1-b)*t), c.A}
}

// thickLine fills the line from (x0,y0) to (x1,y1), half wide on each side and
// lengthened by half at both ends so joined moves leave no gaps. d0 and d1 are
// the depths of its ends; a pixel is painted only where nothing nearer is.
func thickLine(img *image.RGBA, depth []float32, x0, y0, d0, x1, y1, d1, half float64, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	n := math.Hypot(dx, dy)
	if n == 0 {
		dx, dy, n = 1, 0, 1
	}
	ux, uy := dx/n*half, dy/n*half // along
	nx, ny := -uy, ux              // across
	ex0, ey0, ex1, ey1 := x0-ux, y0-uy, x1+ux, y1+uy
	poly := [4][2]float64{{ex0 + nx, ey0 + ny}, {ex1 + nx, ey1 + ny}, {ex1 - nx, ey1 - ny}, {ex0 - nx, ey0 - ny}}
	// Depth at a pixel: along the line, from d0 at the start to d1 at the end.
	ax, ay, inv := dx/n, dy/n, 1/n
	at := func(px, py float64) float32 {
		t := math.Min(1, math.Max(0, ((px-x0)*ax+(py-y0)*ay)*inv))
		return float32(d0 + (d1-d0)*t)
	}
	fillConvex(img, depth, poly, at, c)
}

// fillConvex fills a convex quad: pixels whose centre lies inside and that
// are not nearer already (ties go to the later move).
func fillConvex(img *image.RGBA, depth []float32, p [4][2]float64, at func(x, y float64) float32, c color.RGBA) {
	b := img.Bounds()
	w := b.Dx()
	ymin, ymax := p[0][1], p[0][1]
	for _, q := range p[1:] {
		ymin, ymax = math.Min(ymin, q[1]), math.Max(ymax, q[1])
	}
	y0 := max(b.Min.Y, int(math.Ceil(ymin-0.5)))
	y1 := min(b.Max.Y-1, int(math.Floor(ymax-0.5)))
	for y := y0; y <= y1; y++ {
		cy := float64(y) + 0.5
		left, right := math.Inf(1), math.Inf(-1)
		for i := 0; i < 4; i++ {
			a, e := p[i], p[(i+1)%4]
			if (a[1] <= cy && e[1] > cy) || (e[1] <= cy && a[1] > cy) {
				x := a[0] + (cy-a[1])*(e[0]-a[0])/(e[1]-a[1])
				left, right = math.Min(left, x), math.Max(right, x)
			}
		}
		if left > right {
			continue
		}
		xa := max(b.Min.X, int(math.Ceil(left-0.5)))
		xb := min(b.Max.X-1, int(math.Floor(right-0.5)))
		row := img.Pix[(y-b.Min.Y)*img.Stride:]
		drow := depth[(y-b.Min.Y)*w:]
		for x := xa; x <= xb; x++ {
			d := at(float64(x)+0.5, cy)
			if d > drow[x-b.Min.X] {
				continue
			}
			drow[x-b.Min.X] = d
			i := (x - b.Min.X) * 4
			row[i], row[i+1], row[i+2], row[i+3] = c.R, c.G, c.B, c.A
		}
	}
}

// downscale averages f x f blocks of src into dst (premultiplied colours, so
// the edges against the transparent background stay clean).
func downscale(dst, src *image.RGBA, f int) {
	n := uint32(f * f)
	for y := 0; y < dst.Rect.Dy(); y++ {
		for x := 0; x < dst.Rect.Dx(); x++ {
			var r, g, b, a uint32
			for sy := 0; sy < f; sy++ {
				row := src.Pix[(y*f+sy)*src.Stride:]
				for sx := 0; sx < f; sx++ {
					i := (x*f + sx) * 4
					r += uint32(row[i])
					g += uint32(row[i+1])
					b += uint32(row[i+2])
					a += uint32(row[i+3])
				}
			}
			i := y*dst.Stride + x*4
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(b/n), uint8(a/n)
		}
	}
}
