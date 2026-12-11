package launch

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestToolMap(t *testing.T) {
	if m := ToolMap([]*printer.TrayRef{{Unit: 0, Slot: 0}}); m != nil {
		t.Errorf("filament 1 in slot 1 needs no change, got %v", m)
	}
	m := ToolMap([]*printer.TrayRef{{Unit: 0, Slot: 3}, nil, {Unit: 1, Slot: 1}})
	if m[0] != 3 || m[2] != 5 || len(m) != 2 {
		t.Errorf("map = %v, want 0->3, 2->5", m)
	}
}

func TestRemapTools(t *testing.T) {
	in := "; T0 in a comment\r\nT0\r\nG1 X10 T0\nT1 ; second\nT10\nM104 S200\n"
	var out bytes.Buffer
	n, err := RemapTools(&out, strings.NewReader(in), map[int]int{0: 3, 1: 0})
	if err != nil {
		t.Fatal(err)
	}
	want := "; T0 in a comment\r\nT3\r\nG1 X10 T0\nT0 ; second\nT10\nM104 S200\n"
	if out.String() != want || n != 2 {
		t.Errorf("got %d changes:\n%q\nwant\n%q", n, out.String(), want)
	}
}
