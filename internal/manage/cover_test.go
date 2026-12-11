package manage

import "testing"

func TestCover(t *testing.T) {
	lines := []StockLine{
		{Material: "PLA", Color: "#000000", ColorName: "black", LeftG: 3388},
		{Material: "PLA", Color: "#0000FF", ColorName: "blue", LeftG: 1000},
		{Material: "PETG", Color: "#000000", LeftG: 500},
	}
	c := cover(lines, []Need{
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
}
