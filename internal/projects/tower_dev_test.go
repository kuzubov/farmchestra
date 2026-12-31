package projects

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTowerLocalFiles checks the wipe tower of real files: FARM_TOWER_GLOB=D:/x/*/*.3mf
func TestTowerLocalFiles(t *testing.T) {
	pattern := os.Getenv("FARM_TOWER_GLOB")
	if pattern == "" {
		t.Skip("FARM_TOWER_GLOB not set")
	}
	files, _ := filepath.Glob(pattern)
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			m, _ := Read(f)
			issues := TowerIssues(m)
			if len(issues) == 0 {
				t.Logf("%s: ok", filepath.Base(f))
			}
			for _, is := range issues {
				t.Logf("%s: %s", filepath.Base(f), is.Text)
			}
		})
	}
}
