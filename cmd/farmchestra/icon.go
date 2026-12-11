package main

import (
	"bytes"
	"encoding/binary"
	"image/color"
)

// The tray icon is drawn here, so no picture files are needed: a rounded
// square in the colour of the server state with a white print head over a
// white bed.

var (
	colorRunning  = color.NRGBA{0x2e, 0x9e, 0x4f, 0xff} // green
	colorBusy     = color.NRGBA{0xe0, 0xa1, 0x00, 0xff} // amber: starting or stopping
	colorStopped  = color.NRGBA{0x8a, 0x8f, 0x98, 0xff} // grey
	colorNoAnswer = color.NRGBA{0xd0, 0x45, 0x3a, 0xff} // red: runs but does not answer
)

// trayIconSizes are the sizes in the icon the tray loads (Windows picks one).
var trayIconSizes = []int{16, 20, 24, 32, 48}

// fileIconSizes are the sizes in the icon file used by the desktop shortcut.
var fileIconSizes = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}

// drawIcon draws the icon of one size as top-down RGBA rows.
func drawIcon(n int, bg color.NRGBA) []color.NRGBA {
	const ss = 4 // sub-samples per pixel side, for smooth edges
	px := make([]color.NRGBA, n*n)
	white := color.NRGBA{0xff, 0xff, 0xff, 0xff}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var inBg, inFg int
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					// Point in 0..1 units of the icon.
					u := (float64(x) + (float64(sx)+0.5)/ss) / float64(n)
					v := (float64(y) + (float64(sy)+0.5)/ss) / float64(n)
					if !inRoundRect(u, v, 0.02, 0.02, 0.98, 0.98, 0.22) {
						continue
					}
					inBg++
					if inGlyph(u, v) {
						inFg++
					}
				}
			}
			if inBg == 0 {
				continue
			}
			c := bg
			if inFg > 0 {
				c = mix(bg, white, float64(inFg)/float64(inBg))
			}
			c.A = uint8(255 * inBg / (ss * ss))
			px[y*n+x] = c
		}
	}
	return px
}

// inGlyph: a print head (block and nozzle) above a bed.
func inGlyph(u, v float64) bool {
	switch {
	case inRect(u, v, 0.28, 0.16, 0.72, 0.38): // head block
		return true
	case v >= 0.38 && v <= 0.56: // nozzle: narrows downwards
		half := 0.14 * (0.56 - v) / 0.18
		return u >= 0.5-half-0.03 && u <= 0.5+half+0.03
	case inRect(u, v, 0.16, 0.68, 0.84, 0.82): // bed
		return true
	}
	return false
}

func inRect(u, v, x0, y0, x1, y1 float64) bool {
	return u >= x0 && u <= x1 && v >= y0 && v <= y1
}

func inRoundRect(u, v, x0, y0, x1, y1, r float64) bool {
	if !inRect(u, v, x0, y0, x1, y1) {
		return false
	}
	cx := clamp(u, x0+r, x1-r)
	cy := clamp(v, y0+r, y1-r)
	dx, dy := u-cx, v-cy
	return dx*dx+dy*dy <= r*r
}

func clamp(a, lo, hi float64) float64 {
	if a < lo {
		return lo
	}
	if a > hi {
		return hi
	}
	return a
}

func mix(a, b color.NRGBA, t float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + 0.5) }
	return color.NRGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 0xff}
}

// encodeICO builds a Windows .ico with one 32-bit image per size.
func encodeICO(bg color.NRGBA, sizes []int) []byte {
	var images [][]byte
	for _, n := range sizes {
		images = append(images, dibImage(n, drawIcon(n, bg)))
	}
	var b bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&b, le, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, n := range sizes {
		dim := uint8(n)
		if n >= 256 {
			dim = 0 // 0 means 256
		}
		b.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&b, le, [2]uint16{1, 32})
		_ = binary.Write(&b, le, [2]uint32{uint32(len(images[i])), uint32(offset)})
		offset += len(images[i])
	}
	for _, img := range images {
		b.Write(img)
	}
	return b.Bytes()
}

// dibImage is one icon image: a bitmap header, BGRA rows bottom-up and an
// all-zero AND mask (the alpha channel does the masking).
func dibImage(n int, px []color.NRGBA) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	maskRow := ((n + 31) / 32) * 4
	_ = binary.Write(&b, le, struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}{40, int32(n), int32(2 * n), 1, 32, 0, uint32(n*n*4 + maskRow*n), 0, 0, 0, 0})
	for y := n - 1; y >= 0; y-- {
		for x := 0; x < n; x++ {
			c := px[y*n+x]
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	b.Write(make([]byte, maskRow*n))
	return b.Bytes()
}
