package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func loadString(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

func TestMinimalPrinters(t *testing.T) {
	cfg, err := loadString(t, `
printers:
  - host: 192.168.1.2
    access_code: "12345678"
  - host: 192.168.1.12
  - host: 192.168.1.13
    brand: creality
    label: R1-2-03
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Printers[0].Brand; got != BrandBambu {
		t.Errorf("access code -> %q, want bambu", got)
	}
	if got := cfg.Printers[1].Brand; got != BrandKlipper {
		t.Errorf("no access code -> %q, want klipper", got)
	}
	if got := cfg.Printers[2].Brand; got != BrandKlipper || cfg.Printers[2].Label != "R1-2-03" {
		t.Errorf("creality alias -> %q label %q", got, cfg.Printers[2].Label)
	}
	// A relative data folder is relative to the config file.
	if cfg.Listen != ":8080" || !filepath.IsAbs(cfg.DataDir) || filepath.Base(cfg.DataDir) != "data" {
		t.Errorf("defaults: %q %q", cfg.Listen, cfg.DataDir)
	}
}

func TestLocateAndDefault(t *testing.T) {
	root := t.TempDir()
	exeDir := filepath.Join(root, "dist")
	if err := os.MkdirAll(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Nothing next to the program or above it: the per-user file.
	if got := Locate(exeDir); got != filepath.Join(UserDir(), FileName) {
		t.Errorf("no file: %s", got)
	}
	// One folder up (development layout).
	up := filepath.Join(root, FileName)
	made, err := EnsureDefault(up)
	if err != nil || !made {
		t.Fatalf("default not made: %v %v", made, err)
	}
	if got := Locate(exeDir); got != up {
		t.Errorf("one up: %s", got)
	}
	// Next to the program wins.
	next := filepath.Join(exeDir, FileName)
	if _, err := EnsureDefault(next); err != nil {
		t.Fatal(err)
	}
	if got := Locate(exeDir); got != next {
		t.Errorf("next to: %s", got)
	}
	// An existing file is never overwritten, and the default file loads.
	if made, _ := EnsureDefault(next); made {
		t.Error("existing file written again")
	}
	cfg, err := Load(next)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != filepath.Join(exeDir, "data") || cfg.Listen != ":8080" || cfg.RawLog {
		t.Errorf("default config: %+v", cfg)
	}
}

func TestValidationErrors(t *testing.T) {
	cases := map[string]string{
		"missing host":    "printers:\n  - access_code: \"1\"\n",
		"bambu no code":   "printers:\n  - host: 1.2.3.4\n    brand: bambu\n",
		"duplicate host":  "printers:\n  - host: 1.2.3.4\n  - host: 1.2.3.4\n",
		"duplicate label": "printers:\n  - host: 1.2.3.4\n    label: A\n  - host: 1.2.3.5\n    label: A\n",
	}
	for name, y := range cases {
		if _, err := loadString(t, y); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestSetDataDir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	body := "listen: \":8080\"\ndata_dir: \"data\"       # comment kept\nhostname: \"farm\"\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// A Windows path is absolute only on Windows; elsewhere check an absolute
	// path with the characters that need quoting in YAML.
	target := `D:\FarmData`
	if runtime.GOOS != "windows" {
		target = `/srv/farm data/it's here`
	}
	if err := SetDataDir(p, target); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != target || cfg.Hostname != "farm" {
		t.Fatalf("got data_dir=%q hostname=%q", cfg.DataDir, cfg.Hostname)
	}
	b, _ := os.ReadFile(p)
	want := "listen: \":8080\"\ndata_dir: '" + strings.ReplaceAll(target, "'", "''") + "'  # comment kept\nhostname: \"farm\"\n"
	if string(b) != want {
		t.Fatalf("file:\n%s\nwant:\n%s", b, want)
	}
}
