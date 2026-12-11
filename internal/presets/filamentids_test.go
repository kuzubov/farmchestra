package presets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFilamentIDs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "resources", "profiles", "BBL", "filament")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"Bambu PLA Pure @base.json":             `{"name": "Bambu PLA Pure @base", "filament_id": "GFA19"}`,
		"Bambu PLA Pure @BBL H2S.json":          `{"name": "Bambu PLA Pure @BBL H2S", "inherits": "Bambu PLA Pure @base"}`,
		"Bambu Support For PLA-PETG @base.json": `{"name": "Bambu Support For PLA/PETG @base", "filament_id": "GFS05"}`,
		"fdm_filament_pla.json":                 `{"name": "fdm_filament_pla", "filament_id": "X"}`,
		"broken.json":                           `{`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ids := FilamentIDs(filepath.Join(root, "bambu-studio.exe"))
	if len(ids) != 2 || ids["GFA19"] != "Bambu PLA Pure" || ids["GFS05"] != "Bambu Support For PLA/PETG" {
		t.Fatalf("ids %v", ids)
	}
	if FilamentIDs("") != nil || FilamentIDs(filepath.Join(t.TempDir(), "x.exe")) != nil {
		t.Fatal("ids from nothing")
	}
}
