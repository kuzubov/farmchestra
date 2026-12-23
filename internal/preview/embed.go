package preview

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

// Size of the picture put into a Bambu file. The A2L takes 512x512 in
// plate_N_small.png (the slicer writes 128x128 there).
const bambuSize = 512

// Sizes of the thumbnails put into a G-code: the K2 shows the first block.
var gcodeSizes = []int{300, 96}

var plateGcode = regexp.MustCompile(`^Metadata/plate_(\d+)\.gcode$`)

// Into3MF writes a copy of the Bambu .gcode.3mf src to dst with the plate
// pictures (plate_N.png, plate_N_small.png) drawn from the plate's G-code in
// the given colours. plate is the plate number; 0 takes the only plate.
// Pictures of the model that a downloaded project carries (Auxiliaries/) are
// left out and the file's cover is the plate picture, as in the files Bambu
// Studio sends: with a cover in Auxiliaries an H2S showed no picture.
func Into3MF(dst, src string, plate int, colors []color.RGBA) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	var gcode *zip.File
	n := 0
	for _, f := range zr.File {
		m := plateGcode.FindStringSubmatch(f.Name)
		if m == nil {
			continue
		}
		p, _ := strconv.Atoi(m[1])
		if p == plate || (plate <= 0 && gcode == nil) {
			gcode, n = f, p
		}
	}
	if gcode == nil {
		return fmt.Errorf("no G-code of plate %d in %s", plate, path.Base(src))
	}
	rc, err := gcode.Open()
	if err != nil {
		return err
	}
	segs, err := Parse(rc)
	rc.Close()
	if err != nil {
		return err
	}
	if len(segs) == 0 {
		return fmt.Errorf("no extrusion in the G-code")
	}
	pic, err := encode(Render(segs, colors, bambuSize))
	if err != nil {
		return err
	}
	replace := map[string][]byte{
		fmt.Sprintf("Metadata/plate_%d.png", n):       pic,
		fmt.Sprintf("Metadata/plate_%d_small.png", n): pic,
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "Auxiliaries/") {
			continue
		}
		if f.Name == "_rels/.rels" {
			if err = copyRels(zw, f, fmt.Sprintf("/Metadata/plate_%d.png", n)); err != nil {
				break
			}
			continue
		}
		data, ok := replace[f.Name]
		if !ok {
			if err = zw.Copy(f); err != nil {
				break
			}
			continue
		}
		// Stored with the sizes in the header and no data descriptor, as the
		// slicer writes its pictures.
		hdr := &zip.FileHeader{Name: f.Name, Method: zip.Store, Modified: f.Modified,
			CRC32: crc32.ChecksumIEEE(data), CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))}
		var w io.Writer
		if w, err = zw.CreateRaw(hdr); err != nil {
			break
		}
		if _, err = w.Write(data); err != nil {
			break
		}
	}
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

var auxTarget = regexp.MustCompile(`Target="/?Auxiliaries/[^"]*"`)

// copyRels copies the package relations with those to a picture in
// Auxiliaries pointed at cover.
func copyRels(zw *zip.Writer, f *zip.File, cover string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return err
	}
	if !auxTarget.Match(data) {
		return zw.Copy(f)
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
	if err != nil {
		return err
	}
	_, err = w.Write(auxTarget.ReplaceAll(data, []byte(`Target="`+cover+`"`)))
	return err
}

// IntoGCode writes a copy of the G-code src to dst with thumbnails drawn from
// it in the given colours, placed before any thumbnails it already has (right
// after the header block, or at the top).
func IntoGCode(dst, src string, colors []color.RGBA) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	segs, err := Parse(in)
	in.Close()
	if err != nil {
		return err
	}
	if len(segs) == 0 {
		return fmt.Errorf("no extrusion in the G-code")
	}
	pic := Render(segs, colors, gcodeSizes[0])
	var block strings.Builder
	block.WriteString(";\n; THUMBNAIL_BLOCK_START\n")
	for i, size := range gcodeSizes {
		img := image.Image(pic)
		if size != pic.Rect.Dx() {
			img = scale(pic, size)
		}
		data, err := encode(img)
		if err != nil {
			return err
		}
		if i > 0 {
			block.WriteString(";\n")
		}
		writeThumb(&block, size, data)
	}
	block.WriteString("; THUMBNAIL_BLOCK_END\n;\n")

	if in, err = os.Open(src); err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(out, 1<<20)
	err = insertAfterHeader(w, bufio.NewReaderSize(in, 1<<20), block.String())
	if ferr := w.Flush(); err == nil {
		err = ferr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

// insertAfterHeader copies r to w with text put after the "; HEADER_BLOCK_END"
// line when the header block opens the file, otherwise at the top.
func insertAfterHeader(w io.Writer, r *bufio.Reader, text string) error {
	first, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	if !strings.HasPrefix(strings.TrimSpace(first), "; HEADER_BLOCK_START") {
		if _, err := io.WriteString(w, text+first); err != nil {
			return err
		}
		_, err := io.Copy(w, r)
		return err
	}
	if _, err := io.WriteString(w, first); err != nil {
		return err
	}
	for i := 0; i < 200; i++ { // the header is a few lines
		line, err := r.ReadString('\n')
		if _, werr := io.WriteString(w, line); werr != nil {
			return werr
		}
		if strings.HasPrefix(strings.TrimSpace(line), "; HEADER_BLOCK_END") {
			break
		}
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, text); err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// writeThumb writes one PNG thumbnail block in the PrusaSlicer/Orca format.
func writeThumb(b *strings.Builder, size int, png []byte) {
	data := base64.StdEncoding.EncodeToString(png)
	fmt.Fprintf(b, "; thumbnail begin %dx%d %d\n", size, size, len(data))
	for i := 0; i < len(data); i += 78 {
		fmt.Fprintf(b, "; %s\n", data[i:min(i+78, len(data))])
	}
	b.WriteString("; thumbnail end\n")
}

func scale(src *image.RGBA, size int) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(dst, dst.Rect, src, src.Rect, draw.Src, nil)
	return dst
}

func encode(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img)
	return b.Bytes(), err
}

// ParseColor reads "#RRGGBB", "RRGGBB" or "RRGGBBAA"; ok is false for
// anything else.
func ParseColor(s string) (color.RGBA, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 && len(s) != 8 {
		return color.RGBA{}, false
	}
	v, err := strconv.ParseUint(s[:6], 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}, true
}

// Picture draws a print file (Bambu .gcode.3mf: the given plate, 0 the only
// one; else a G-code) as a size x size PNG in the given colours.
func Picture(src string, plate int, colors []color.RGBA, size int) ([]byte, error) {
	var segs []Seg
	if strings.HasSuffix(strings.ToLower(src), ".3mf") {
		zr, err := zip.OpenReader(src)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		var gcode *zip.File
		for _, f := range zr.File {
			if m := plateGcode.FindStringSubmatch(f.Name); m != nil {
				if p, _ := strconv.Atoi(m[1]); p == plate || (plate <= 0 && gcode == nil) {
					gcode = f
				}
			}
		}
		if gcode == nil {
			return nil, fmt.Errorf("no G-code of plate %d in %s", plate, path.Base(src))
		}
		rc, err := gcode.Open()
		if err != nil {
			return nil, err
		}
		segs, err = Parse(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
	} else {
		in, err := os.Open(src)
		if err != nil {
			return nil, err
		}
		segs, err = Parse(in)
		in.Close()
		if err != nil {
			return nil, err
		}
	}
	if len(segs) == 0 {
		return nil, fmt.Errorf("no extrusion in the G-code")
	}
	return encode(Render(segs, colors, size))
}
