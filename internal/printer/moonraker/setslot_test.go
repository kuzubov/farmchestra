package moonraker

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestModifyMaterial(t *testing.T) {
	b, err := modifyMaterial(printer.SlotSetting{Unit: 0, Slot: 2, ProfileID: "001001", Type: "PLA", Color: "2850E080"},
		knownCodes["01001"])
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"boxId":1`, `"id":2`, `"rfid":"01001"`, `"type":"PLA"`, `"name":"Hyper PLA"`,
		`"color":"#02850e0"`, `"minTemp":190.0`, `"maxTemp":240.0`, `"pressure":0.04`, `"vendor":"Creality"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m["method"] != "set" {
		t.Fatalf("not a set message: %s", s)
	}
	// A Bambu filament id is not a Creality material code.
	if _, err := modifyMaterial(printer.SlotSetting{ProfileID: "GFA01", Type: "PLA", Color: "000000"}, codeName{"x", "x"}); err == nil {
		t.Fatal("GFA01 accepted")
	}
	if got := baseMaterial("PETG-CF"); got != "PETG" {
		t.Fatalf("PETG-CF -> %s", got)
	}
}
