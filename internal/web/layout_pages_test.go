package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every page with blocks to arrange must be one the server keeps a layout for.
func TestLayoutPagesKnown(t *testing.T) {
	name := regexp.MustCompile(`<Blocks\s+page="([^"]+)"`)
	found := map[string]bool{}
	err := filepath.WalkDir("../../web/src", func(p string, d os.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(p, ".svelte") {
			return err
		}
		b, err := os.ReadFile(p)
		for _, m := range name.FindAllStringSubmatch(string(b), -1) {
			found[m[1]] = true
			if !layoutPages[m[1]] {
				t.Errorf("%s: page %q is not in layoutPages", p, m[1])
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for p := range layoutPages {
		if !found[p] {
			t.Errorf("no page %q in the UI", p)
		}
	}
}
