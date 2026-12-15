package main

import (
	"image"
	"image/color"

	"github.com/kuzubov/farmchestra/internal/logo"
)

// The tray icon is the Farmchestra logo with a round dot in the bottom right
// corner in the colour of the server state.

var (
	colorRunning  = color.NRGBA{0x2e, 0x9e, 0x4f, 0xff} // green
	colorBusy     = color.NRGBA{0xe0, 0xa1, 0x00, 0xff} // amber: starting or stopping
	colorStopped  = color.NRGBA{0x8a, 0x8f, 0x98, 0xff} // grey
	colorNoAnswer = color.NRGBA{0xd0, 0x45, 0x3a, 0xff} // red: runs but does not answer
)

// trayIconSizes are the sizes in the icon the tray loads (Windows picks one).
var trayIconSizes = []int{16, 20, 24, 32, 48}

// trayIcon is the .ico of the tray for one server state.
func trayIcon(state color.NRGBA) []byte {
	var imgs []*image.NRGBA
	for _, n := range trayIconSizes {
		img := logo.Render(n)
		dot(img, state)
		imgs = append(imgs, img)
	}
	return logo.ICO(imgs)
}

// dot paints the state dot with a white ring, so it stands out on the logo.
func dot(img *image.NRGBA, c color.NRGBA) {
	const ss = 4 // sub-samples per pixel side, for smooth edges
	n := float64(img.Bounds().Dx())
	cx, cy := 0.76*n, 0.76*n
	rIn, rOut := 0.19*n, 0.19*n+max(1, 0.05*n)
	ring := image.NewAlpha(img.Bounds())
	fill := image.NewAlpha(img.Bounds())
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			var in, on int
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					dx := float64(x) + (float64(sx)+0.5)/ss - cx
					dy := float64(y) + (float64(sy)+0.5)/ss - cy
					d := dx*dx + dy*dy
					if d <= rOut*rOut {
						on++
					}
					if d <= rIn*rIn {
						in++
					}
				}
			}
			ring.SetAlpha(x, y, color.Alpha{uint8(255 * on / (ss * ss))})
			fill.SetAlpha(x, y, color.Alpha{uint8(255 * in / (ss * ss))})
		}
	}
	logo.Over(img, ring, color.NRGBA{0xff, 0xff, 0xff, 0xff})
	logo.Over(img, fill, c)
}
