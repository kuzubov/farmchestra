package logo

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
)

// ICO builds a Windows .ico with one image per picture (square, up to 256).
// Pictures of 64 pixels and more are stored as PNG, smaller ones as 32-bit
// bitmaps, which every Windows part reads.
func ICO(imgs []*image.NRGBA) []byte {
	var data [][]byte
	for _, img := range imgs {
		if img.Bounds().Dx() >= 64 {
			var b bytes.Buffer
			_ = png.Encode(&b, img)
			data = append(data, b.Bytes())
		} else {
			data = append(data, dib(img))
		}
	}
	var b bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&b, le, [3]uint16{0, 1, uint16(len(imgs))})
	offset := 6 + 16*len(imgs)
	for i, img := range imgs {
		dim := uint8(img.Bounds().Dx())
		if img.Bounds().Dx() >= 256 {
			dim = 0 // 0 means 256
		}
		b.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&b, le, [2]uint16{1, 32})
		_ = binary.Write(&b, le, [2]uint32{uint32(len(data[i])), uint32(offset)})
		offset += len(data[i])
	}
	for _, d := range data {
		b.Write(d)
	}
	return b.Bytes()
}

// dib is one icon image: a bitmap header, BGRA rows bottom-up and an
// all-zero AND mask (the alpha channel does the masking).
func dib(img *image.NRGBA) []byte {
	n := img.Bounds().Dx()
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
			c := img.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	b.Write(make([]byte, maskRow*n))
	return b.Bytes()
}
