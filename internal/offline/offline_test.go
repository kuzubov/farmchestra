package offline

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// allowed are the internet hosts that may appear in the source, and why.
var allowed = map[string]string{
	"github.com":               "links to the project's source code (About page) and to Creality's, opened by the user",
	"lucide.dev":               "license notice of the icons, a comment",
	"openfilamentdatabase.org": "credit of the colour names (About page), opened by the user",
	"wiki.bambulab.com":        "link to Bambu's error code wiki next to an error, opened by the user",
	"wiki.creality.com":        "link to Creality's page about an error, opened by the user",
	"api.github.com":           "Creality's error code table, downloaded only when a person presses the button in Settings (see TestDownloadOnlyByHand)",
	"e.bambulab.com":           "Bambu's error code catalog, downloaded only when a person presses the button in Settings (see TestDownloadOnlyByHand)",
}

// local hosts are fine: they are this computer or the local network.
var local = regexp.MustCompile(`^(localhost|127\.\d+\.\d+\.\d+|10\.\d+\.\d+\.\d+|192\.168\.\d+\.\d+|` +
	`172\.(1[6-9]|2\d|3[01])\.\d+\.\d+|[a-z0-9-]+\.local|example\.(com|org|net)|0\.0\.0\.0)$`)

var urlRe = regexp.MustCompile(`(?i)\b(?:https?|wss?|ftps?|mqtts?)://([a-z0-9.\-]+)`)

// sources are the files that end up in the programs or the pages they serve.
var sourceExt = map[string]bool{".go": true, ".ts": true, ".svelte": true, ".js": true, ".html": true, ".css": true, ".json": true}

// The catalog download is called from one place: the request the button in
// Settings sends. Nothing that runs by itself may use it.
func TestDownloadOnlyByHand(t *testing.T) {
	call := regexp.MustCompile(`\b(?:catalog|cat|c)\.Download(?:Creality)?\(|hms\.(?:DownloadURL|CrealityPage)`)
	var found []string
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), "internal/hms\"") && call.Match(b) {
				found = append(found, filepath.ToSlash(path))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) != 1 || found[0] != "../../internal/web/hmscatalog.go" {
		t.Errorf("the download is used in %v, want only the handler of the button", found)
	}
}

func TestNoInternetAddresses(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	skipDir := map[string]bool{"node_modules": true, "dist": true, ".git": true, "site": true, "data": true, "testdata": true}
	checked := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir[d.Name()] || strings.HasPrefix(d.Name(), ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if !sourceExt[filepath.Ext(path)] || !(strings.HasPrefix(rel, "cmd/") || strings.HasPrefix(rel, "internal/") || strings.HasPrefix(rel, "web/")) {
			return nil
		}
		if strings.HasSuffix(rel, "package-lock.json") || strings.HasSuffix(rel, "package.json") ||
			strings.HasPrefix(rel, "internal/offline/") || strings.HasSuffix(rel, "_test.go") ||
			strings.HasPrefix(rel, "web/tsconfig") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		for i, line := range strings.Split(string(b), "\n") {
			for _, m := range urlRe.FindAllStringSubmatch(line, -1) {
				host := strings.ToLower(strings.TrimSuffix(m[1], "."))
				if strings.Trim(host, ".-") == "" || local.MatchString(host) { // "https://..." placeholders
					continue
				}
				if _, ok := allowed[host]; ok {
					continue
				}
				t.Errorf("%s:%d: internet address %q: Farmchestra must not connect to the internet "+
					"(if this is only a link the user clicks, add the host to the allowed list with the reason)", rel, i+1, m[0])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 100 {
		t.Fatalf("only %d files checked: the walk missed the source tree", checked)
	}
}
