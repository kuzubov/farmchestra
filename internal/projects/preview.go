package projects

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif" // decoders for uploaded photos
	"image/jpeg"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/kuzubov/farmchestra/internal/store"
)

// Preview sizes: the longest side in pixels of the small copies made for
// lists (twice the size they are shown at, for sharp high-density screens).
const (
	PreviewSmall  = 160 // queue rows, project list rows
	PreviewMedium = 440 // catalog cards
)

// HasPicture tells whether a file can be shown as a picture: a slicer
// project or print file with an embedded preview, or a photo.
func HasPicture(f store.ProjectFile) bool {
	return f.Thumb || (f.Kind == FileImage && !strings.HasSuffix(strings.ToLower(f.Path), ".heic"))
}

// Files a sending program keeps in a variant's folder (see SaveVariantFile).
const (
	// ParamsFile holds the parameters the variant was generated with.
	ParamsFile = "generator_params.json"
	// RenderName is the base name of a rendered preview (render.png, ...).
	RenderName = "render"
)

// IsRender tells whether a file is a rendered preview sent with a variant:
// shown only while there is no real photo.
func IsRender(f store.ProjectFile) bool {
	base := path.Base(f.Path)
	return f.Kind == FileImage && strings.HasPrefix(f.Path, "slicer/") &&
		strings.EqualFold(strings.TrimSuffix(base, path.Ext(base)), RenderName)
}

// CoverOf picks the picture of a project. For a variant (queue tasks) the
// variant's own photo comes first (the newest one: a person adds a photo of
// what was printed), then a rendered preview sent with it, then its slicer
// project, as variants of one product usually look different; then the
// picture a person chose, then any slicer project, then a photo. 0 = none.
func CoverOf(p store.Project, files []store.ProjectFile, variant string) int64 {
	var ownPhoto, render, inVariant, chosen, slicer, photo int64
	var ownTime time.Time
	for _, f := range files {
		if !HasPicture(f) {
			continue
		}
		if variant != "" && f.Kind == FileImage && VariantOf(f.Path) == variant {
			if IsRender(f) {
				render = f.ID
			} else if ownPhoto == 0 || f.ModTime.After(ownTime) {
				ownPhoto, ownTime = f.ID, f.ModTime
			}
		}
		if p.CoverPath != "" && f.Path == p.CoverPath {
			chosen = f.ID
		}
		if variant != "" && inVariant == 0 && f.Kind == FileSlicer && VariantOf(f.Path) == variant {
			inVariant = f.ID
		}
		if slicer == 0 && f.Kind == FileSlicer {
			slicer = f.ID
		}
		if photo == 0 && f.Kind == FileImage {
			photo = f.ID
		}
	}
	for _, id := range []int64{ownPhoto, render, inVariant, chosen, slicer, photo} {
		if id != 0 {
			return id
		}
	}
	return 0
}

// PreviewPath returns a small copy of a file's picture, at most size pixels
// on its longest side, made on first use and kept in the project's .farm
// folder until the picture changes. A picture already that small is
// returned as it is.
func (m *Manager) PreviewPath(ctx context.Context, p *store.Project, fileID int64, size int) (string, error) {
	src, err := m.ThumbPath(ctx, p, fileID)
	if err != nil {
		return "", err
	}
	si, err := os.Stat(src)
	if err != nil {
		return "", ErrNotFound
	}
	dst := filepath.Join(m.Dir(p), farmDir, "thumbs", fmt.Sprintf("%d_%d", fileID, size))
	for _, ext := range []string{".jpg", ".png"} {
		if di, err := os.Stat(dst + ext); err == nil && !di.ModTime().Before(si.ModTime()) {
			return dst + ext, nil
		}
	}
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	out, err := makePreview(src, dst, size)
	if err != nil {
		m.log.Warn("project preview", "project", p.Code, "file", fileID, "err", err)
		return src, nil // the full picture still shows
	}
	return out, nil
}

// makePreview scales the picture in src down to size and writes it next to
// dst: JPEG for photos, PNG for pictures with transparent parts (slicer
// renders), so they sit on any background.
func makePreview(src, dst string, size int) (string, error) {
	f, err := os.Open(src)
	if err != nil {
		return "", err
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		return "", err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("empty picture")
	}
	if w > size || h > size {
		if w >= h {
			w, h = size, max(1, h*size/b.Dx())
		} else {
			w, h = max(1, w*size/b.Dy()), size
		}
	}
	small := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(small, small.Bounds(), img, b, xdraw.Src, nil)

	var buf bytes.Buffer
	ext := ".jpg"
	if transparent(small) {
		ext = ".png"
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		err = enc.Encode(&buf, small)
	} else {
		err = jpeg.Encode(&buf, small, &jpeg.Options{Quality: 82})
	}
	if err != nil {
		return "", err
	}
	// Slicer renders are stored well packed: a scaled copy can come out
	// bigger than the picture itself, then the picture is kept as it is.
	if srcExt := strings.ToLower(filepath.Ext(src)); srcExt == ".png" || srcExt == ".jpg" || srcExt == ".jpeg" {
		if orig, err := os.ReadFile(src); err == nil && len(orig) <= buf.Len() {
			buf.Reset()
			buf.Write(orig)
			ext = map[string]string{".png": ".png", ".jpg": ".jpg", ".jpeg": ".jpg"}[srcExt]
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	// The other format of an older copy must not shadow the new one.
	_ = os.Remove(dst + ".jpg")
	_ = os.Remove(dst + ".png")
	tmp := dst + ext + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst+ext); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dst + ext, nil
}

func transparent(img *image.NRGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0xff {
			return true
		}
	}
	return false
}

// dropThumbs removes a file's preview and its small copies.
func (m *Manager) dropThumbs(p *store.Project, fileID int64) {
	_ = os.Remove(m.thumbPath(p, fileID))
	dir := filepath.Join(m.Dir(p), farmDir, "thumbs")
	old, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("%d_*", fileID)))
	for _, f := range old {
		_ = os.Remove(f)
	}
}
