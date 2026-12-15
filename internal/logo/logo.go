// Package logo draws the Farmchestra logo (farmchestra.svg, "Fc / Direct")
// at any size, so every icon - program files, the tray, the web pages - comes
// from one drawing. Only what the logo uses is read: filled <path> elements
// with absolute M, L, H, V, C and Z commands.
package logo

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"regexp"
	"strconv"

	"golang.org/x/image/vector"
)

//go:embed farmchestra.svg
var svg string

// SVG is the logo drawing itself.
func SVG() string { return svg }

type shape struct {
	fill color.NRGBA
	cmds []cmd
}

type cmd struct {
	op  byte
	arg []float32
}

var (
	viewBox float32
	shapes  []shape
)

func init() {
	var err error
	viewBox, shapes, err = parse(svg)
	if err != nil {
		panic("logo: " + err.Error())
	}
}

var (
	reViewBox = regexp.MustCompile(`viewBox="0 0 ([0-9.]+) ([0-9.]+)"`)
	rePath    = regexp.MustCompile(`<path[^>]*\sfill="#([0-9A-Fa-f]{6})"[^>]*\sd="([^"]*)"`)
	reToken   = regexp.MustCompile(`[MLHVCZmlhvcz]|-?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][-+]?[0-9]+)?`)
)

func parse(s string) (float32, []shape, error) {
	m := reViewBox.FindStringSubmatch(s)
	if m == nil || m[1] != m[2] {
		return 0, nil, fmt.Errorf("no square viewBox")
	}
	vb, _ := strconv.ParseFloat(m[1], 32)
	var out []shape
	for _, p := range rePath.FindAllStringSubmatch(s, -1) {
		rgb, _ := strconv.ParseUint(p[1], 16, 32)
		sh := shape{fill: color.NRGBA{uint8(rgb >> 16), uint8(rgb >> 8), uint8(rgb), 0xff}}
		var op byte
		var nums []float32
		flush := func() error {
			if op == 0 {
				return nil
			}
			n := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'Z': 0}[op]
			if n == 0 {
				sh.cmds = append(sh.cmds, cmd{op: op})
				return nil
			}
			if len(nums) == 0 || len(nums)%n != 0 {
				return fmt.Errorf("command %c: %d numbers", op, len(nums))
			}
			for i := 0; i < len(nums); i += n {
				c := op
				if op == 'M' && i > 0 {
					c = 'L' // extra pairs after M are lines
				}
				sh.cmds = append(sh.cmds, cmd{op: c, arg: nums[i : i+n]})
			}
			return nil
		}
		for _, t := range reToken.FindAllString(p[2], -1) {
			if c := t[0]; c >= 'A' && c <= 'z' && c != 'e' && c != 'E' {
				if c >= 'a' {
					return 0, nil, fmt.Errorf("relative command %c not supported", c)
				}
				if err := flush(); err != nil {
					return 0, nil, err
				}
				op, nums = c, nil
				continue
			}
			f, err := strconv.ParseFloat(t, 32)
			if err != nil {
				return 0, nil, err
			}
			nums = append(nums, float32(f))
		}
		if err := flush(); err != nil {
			return 0, nil, err
		}
		out = append(out, sh)
	}
	if len(out) == 0 {
		return 0, nil, fmt.Errorf("no paths")
	}
	return float32(vb), out, nil
}

// Render draws the logo n x n pixels on a transparent background.
func Render(n int) *image.NRGBA {
	return RenderAt(n, color.NRGBA{}, 1)
}

// RenderAt draws the logo scaled to the fraction scale of an n x n picture,
// centred, over the background bg (transparent when bg.A is 0).
func RenderAt(n int, bg color.NRGBA, scale float32) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, n, n))
	if bg.A != 0 {
		draw.Draw(dst, dst.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	}
	k := float32(n) * scale / viewBox
	off := float32(n) * (1 - scale) / 2
	for _, sh := range shapes {
		r := vector.NewRasterizer(n, n)
		var x, y float32
		for _, c := range sh.cmds {
			a := c.arg
			switch c.op {
			case 'M':
				x, y = a[0], a[1]
				r.MoveTo(off+x*k, off+y*k)
			case 'L':
				x, y = a[0], a[1]
				r.LineTo(off+x*k, off+y*k)
			case 'H':
				x = a[0]
				r.LineTo(off+x*k, off+y*k)
			case 'V':
				y = a[0]
				r.LineTo(off+x*k, off+y*k)
			case 'C':
				x, y = a[4], a[5]
				r.CubeTo(off+a[0]*k, off+a[1]*k, off+a[2]*k, off+a[3]*k, off+x*k, off+y*k)
			case 'Z':
				r.ClosePath()
			}
		}
		mask := image.NewAlpha(dst.Bounds())
		r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
		Over(dst, mask, sh.fill)
	}
	return dst
}

// Over paints colour c through the coverage mask onto dst (source over).
func Over(dst *image.NRGBA, mask *image.Alpha, c color.NRGBA) {
	b := dst.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := float64(mask.AlphaAt(x, y).A) / 255 * float64(c.A) / 255
			if a == 0 {
				continue
			}
			d := dst.NRGBAAt(x, y)
			da := float64(d.A) / 255
			oa := a + da*(1-a)
			f := func(s, d uint8) uint8 {
				return uint8((float64(s)*a+float64(d)*da*(1-a))/oa + 0.5)
			}
			dst.SetNRGBA(x, y, color.NRGBA{f(c.R, d.R), f(c.G, d.G), f(c.B, d.B), uint8(oa*255 + 0.5)})
		}
	}
}
