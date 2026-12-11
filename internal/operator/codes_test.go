package operator

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestLearnCodes(t *testing.T) {
	s := New(nil, nil, nil, nil, nil)
	st := printer.Status{Brand: "klipper", Trays: []printer.Tray{
		{Unit: 0, Slot: 0, Type: "PLA", ProfileID: "001001"},
		{Unit: 0, Slot: 1, Type: "PETG", ProfileID: "006002", Unidentified: true}, // not trusted
		{Unit: 0, Slot: 2, Empty: true},
	}}
	s.mu.Lock()
	s.learnCodesLocked(st)
	s.mu.Unlock()
	if c := s.CrealityCode("pla"); c != "001001" {
		t.Errorf("PLA code %q", c)
	}
	if c := s.CrealityCode("PETG"); c != "" {
		t.Errorf("PETG learned from an unidentified slot: %q", c)
	}
	s.mu.Lock()
	s.learnCodesLocked(printer.Status{Brand: "bambu", Trays: []printer.Tray{{Unit: 0, Type: "ABS", ProfileID: "GFB99"}}})
	s.mu.Unlock()
	if c := s.CrealityCode("ABS"); c != "" {
		t.Errorf("learned from a Bambu printer: %q", c)
	}
}
