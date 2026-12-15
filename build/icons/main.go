// Command icons writes every icon file of the project from the logo
// (internal/logo/farmchestra.svg). Run it from the repository root after the
// logo changes:
//
//	go run ./build/icons
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"

	"github.com/kuzubov/farmchestra/internal/logo"
)

var white = color.NRGBA{0xff, 0xff, 0xff, 0xff}

func main() {
	plain := func(n int) *image.NRGBA { return logo.Render(n) }
	// Phones put home screen icons on their own shape: an opaque square, the
	// logo kept inside the safe zone.
	touch := func(n int) *image.NRGBA { return logo.RenderAt(n, white, 0.84) }
	maskable := func(n int) *image.NRGBA { return logo.RenderAt(n, white, 0.66) }

	pngs := []struct {
		path string
		n    int
		draw func(int) *image.NRGBA
	}{
		{"build/windows/icon.png", 256, plain},
		{"build/windows/icon32.png", 32, plain},
		{"build/windows/icon16.png", 16, plain},
		{"web/public/favicon-32.png", 32, plain},
		{"web/public/icon-192.png", 192, plain},
		{"web/public/icon-512.png", 512, plain},
		{"web/public/apple-touch-icon.png", 180, touch},
		{"web/public/icon-maskable-512.png", 512, maskable},
		{"site/icon-192.png", 192, plain},
	}
	for _, p := range pngs {
		var b bytes.Buffer
		if err := png.Encode(&b, p.draw(p.n)); err != nil {
			fail(err)
		}
		write(p.path, b.Bytes())
	}

	icos := []struct {
		path  string
		sizes []int
	}{
		{"build/windows/farmchestra.ico", []int{16, 20, 24, 32, 40, 48, 64, 128, 256}},
		{"web/public/favicon.ico", []int{16, 32, 48}},
		{"site/favicon.ico", []int{16, 32, 48}},
	}
	for _, f := range icos {
		var imgs []*image.NRGBA
		for _, n := range f.sizes {
			imgs = append(imgs, logo.Render(n))
		}
		write(f.path, logo.ICO(imgs))
	}
}

func write(path string, b []byte) {
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fail(err)
	}
	fmt.Println("wrote", path)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "icons:", err)
	os.Exit(1)
}
