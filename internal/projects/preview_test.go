package projects

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

func TestCoverOf(t *testing.T) {
	files := []store.ProjectFile{
		{ID: 1, Path: "photos/a.jpg", Kind: FileImage},
		{ID: 2, Path: "slicer/x.3mf", Kind: FileSlicer, Thumb: true},
		{ID: 3, Path: "slicer/big/y.3mf", Kind: FileSlicer, Thumb: true},
		{ID: 4, Path: "slicer/plain.3mf", Kind: FileSlicer},
	}
	p := store.Project{}
	if got := CoverOf(p, files, ""); got != 2 {
		t.Fatalf("auto cover = %d, want 2", got)
	}
	if got := CoverOf(p, files, "big"); got != 3 {
		t.Fatalf("variant cover = %d, want 3", got)
	}
	p.CoverPath = "photos/a.jpg"
	if got := CoverOf(p, files, ""); got != 1 {
		t.Fatalf("chosen cover = %d, want 1", got)
	}
	if got := CoverOf(p, files, "none"); got != 1 {
		t.Fatalf("variant without picture = %d, want the chosen 1", got)
	}
	p.CoverPath = "slicer/plain.3mf" // no picture: ignored
	if got := CoverOf(p, files, ""); got != 2 {
		t.Fatalf("cover without picture = %d, want 2", got)
	}
	// Photos of a variant come first, the newest one.
	now := time.Now()
	files = append(files,
		store.ProjectFile{ID: 5, Path: "slicer/big/old.jpg", Kind: FileImage, ModTime: now.Add(-time.Hour)},
		store.ProjectFile{ID: 6, Path: "slicer/big/new.jpg", Kind: FileImage, ModTime: now})
	if got := CoverOf(p, files, "big"); got != 6 {
		t.Fatalf("variant photo = %d, want 6", got)
	}
	if got := CoverOf(p, files, ""); got != 2 {
		t.Fatalf("product cover with variant photos = %d, want 2", got)
	}
}

func TestMakePreview(t *testing.T) {
	dir := t.TempDir()
	// An opaque photo becomes a JPEG, a render with transparency a PNG.
	photo := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	for i := range photo.Pix {
		photo.Pix[i] = 0xff
	}
	render := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	render.Set(256, 256, color.NRGBA{R: 200, A: 255})
	write := func(name string, enc func(*os.File) error) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := enc(f); err != nil {
			t.Fatal(err)
		}
		f.Close()
		return p
	}
	src1 := write("photo.jpg", func(f *os.File) error { return jpeg.Encode(f, photo, nil) })
	src2 := write("render.png", func(f *os.File) error { return png.Encode(f, render) })

	out, err := makePreview(src1, filepath.Join(dir, "1_160"), 160)
	if err != nil || filepath.Ext(out) != ".jpg" {
		t.Fatalf("photo preview %q, %v", out, err)
	}
	if b := decodeBounds(t, out); b.Dx() != 160 || b.Dy() != 120 {
		t.Fatalf("photo preview size %v", b)
	}
	out, err = makePreview(src2, filepath.Join(dir, "2_160"), 160)
	if err != nil || filepath.Ext(out) != ".png" {
		t.Fatalf("render preview %q, %v", out, err)
	}
	if b := decodeBounds(t, out); b.Dx() != 160 || b.Dy() != 160 {
		t.Fatalf("render preview size %v", b)
	}
}

func decodeBounds(t *testing.T, p string) image.Rectangle {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img.Bounds()
}
