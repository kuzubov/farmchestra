package manage

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/store"
)

func TestCover(t *testing.T) {
	lines := []StockLine{
		{Material: "PLA", Color: "#000000", ColorName: "black", LeftG: 3388},
		{Material: "PLA", Color: "#0000FF", ColorName: "blue", LeftG: 1000},
		{Material: "PETG", Color: "#000000", LeftG: 500},
	}
	c := cover(lines, nil, []Need{
		{Key: "a", Material: "PLA", Color: "#161616", G: 300}, // near black
		{Key: "b", Material: "pla", Color: "#000000", G: 200}, // the same line
		{Key: "c", Material: "PLA", Color: "#FF0000", G: 50},  // no red in stock
		{Key: "d", Material: "PLA", Color: "", G: 100},        // any colour
	})
	if len(c.Lines) != 1 || c.Lines[0].ColorName != "black" || c.Lines[0].NeedG != 500 {
		t.Fatalf("lines %+v", c.Lines)
	}
	if c.Needs[0].Line != 0 || c.Needs[1].Line != 0 || c.Needs[2].Line != -1 {
		t.Fatalf("needs %+v", c.Needs)
	}
	if !c.Needs[3].Any || c.Needs[3].AnyLeftG != 4388 {
		t.Fatalf("any colour %+v", c.Needs[3])
	}
	// What prints now is off what is left, and the stock itself stays as it is.
	c = cover(lines, []store.FilamentUse{
		{Material: "PLA", Color: "0000FF", Grams: 385.7},
		{Material: "PLA", Color: "#FF0000", Grams: 40}, // no red in stock
	}, []Need{{Key: "slot", Material: "PLA", Color: "#0000FF"}, {Key: "any", Material: "PLA"}})
	if l := c.Lines[0]; l.LeftG != 614 || l.PrintingG != 386 || lines[1].LeftG != 1000 {
		t.Fatalf("running print %+v, stock %+v", l, lines[1])
	}
	if c.Needs[1].AnyLeftG != 4002 {
		t.Fatalf("any colour with a running print %+v", c.Needs[1])
	}
}
