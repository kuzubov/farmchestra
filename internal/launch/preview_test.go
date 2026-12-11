package launch

import (
	"image/color"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
)

func TestPreviewColors(t *testing.T) {
	st := printer.Status{Trays: []printer.Tray{
		{Unit: 0, Slot: 1, Color: "00FF00FF"},
		{Unit: 16, Slot: 3, Colors: []string{"0000FFFF", "FFFFFFFF"}},
		{Unit: -1, Slot: 0, ExtID: 255, Color: "FFFF00FF"},
	}}
	used := []projects.Filament{{Slot: 1, Color: "#FFFFFF"}, {Slot: 2, Color: "#FF0000"}, {Slot: 4, Color: "#123456"}}
	mapping := []*printer.TrayRef{{Unit: 0, Slot: 1}, nil, {Unit: 16, Slot: 3}}
	got := previewColors(mapping, st, used)
	want := []color.RGBA{{0, 255, 0, 255}, {255, 0, 0, 255}, {0, 0, 255, 255}, {0x12, 0x34, 0x56, 255}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("filament %d: got %v want %v", i+1, got[i], want[i])
		}
	}
	got = previewColors([]*printer.TrayRef{{Unit: -1, Slot: 0, ExtID: 255}}, st, nil)
	if got[0] != (color.RGBA{255, 255, 0, 255}) {
		t.Fatalf("external spool: %v", got)
	}
}
