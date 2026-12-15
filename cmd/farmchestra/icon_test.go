package main

import (
	"encoding/binary"
	"testing"
)

func TestTrayIcon(t *testing.T) {
	b := trayIcon(colorRunning)
	le := binary.LittleEndian
	if le.Uint16(b[2:]) != 1 || int(le.Uint16(b[4:])) != len(trayIconSizes) {
		t.Fatalf("bad icon header % x", b[:6])
	}
	for i, n := range trayIconSizes {
		e := b[6+16*i:]
		size, off := int(le.Uint32(e[8:])), int(le.Uint32(e[12:]))
		if off+size > len(b) {
			t.Fatalf("size %d: image outside the file", n)
		}
		img := b[off:]
		if int(int32(le.Uint32(img[4:]))) != n || int(int32(le.Uint32(img[8:]))) != 2*n {
			t.Fatalf("size %d: bad bitmap header", n)
		}
		// The corner pixel (bottom-up rows: first is the bottom left) is transparent.
		px := img[40:]
		if px[3] != 0 {
			t.Fatalf("size %d: corner not transparent", n)
		}
	}
}
