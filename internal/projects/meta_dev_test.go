package projects

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestReadLocalFiles prints what Read finds in real files: FARM_META_FILES=a.3mf;b.gcode
func TestReadLocalFiles(t *testing.T) {
	list := os.Getenv("FARM_META_FILES")
	if list == "" {
		t.Skip("FARM_META_FILES not set")
	}
	for _, f := range strings.Split(list, ";") {
		m, thumb := Read(f)
		b, _ := json.MarshalIndent(m, "", " ")
		t.Logf("%s (%s, thumb %d bytes):\n%s", f, KindOf(f), len(thumb), b)
	}
}
