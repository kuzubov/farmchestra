package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kuzubov/farmchestra/internal/presets"
)

// TestSwitchLocalFile switches a real project to another printer model with
// presets from a folder of flattened preset JSON files:
// FARM_SWITCH="in.3mf;out.3mf;Bambu Lab H2D;presets-folder[;nozzle]"; nozzle (a
// printer extruder) pins every filament to it, as a print does.
func TestSwitchLocalFile(t *testing.T) {
	v := os.Getenv("FARM_SWITCH")
	if v == "" {
		t.Skip("FARM_SWITCH not set")
	}
	var a [5]string
	copy(a[:], splitList(v))
	// A farm presets folder (orca.json) is used as it is (read only).
	store := t.TempDir()
	if _, err := os.Stat(filepath.Join(a[3], "orca.json")); err == nil {
		store = a[3]
	}
	st, err := presets.Open(store)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(a[3], "*.json"))
	if store == a[3] {
		files = nil
	}
	var up presets.Upload
	for _, f := range files {
		b, _ := os.ReadFile(f)
		var cfg map[string]json.RawMessage
		if json.Unmarshal(b, &cfg) != nil {
			continue
		}
		delete(cfg, "inherits")
		up.Presets = append(up.Presets, presets.UploadSet{Config: cfg})
	}
	if len(up.Presets) > 0 {
		if _, err := st.Add(up); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := Read(a[0])
	b, _ := json.MarshalIndent(m.Plates, "", " ")
	t.Logf("bed %+v plates %s", m.Bed, b)
	sw := PlanSwitch(m, a[2], st)
	t.Logf("switch %+v", sw)
	if !sw.OK() {
		return
	}
	ch := Changes{Switch: &sw}
	if n, err := strconv.Atoi(a[4]); err == nil {
		ch.Nozzles = map[int]int{}
		for i := range m.Filaments {
			ch.Nozzles[i+1] = n
		}
	}
	if err := Prepare(a[0], a[1], ch); err != nil {
		t.Fatal(err)
	}
}
