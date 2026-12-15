// Package config loads the server configuration file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Config is the top-level server configuration.
type Config struct {
	Listen string `yaml:"listen"` // HTTP listen address, e.g. ":8080"
	// ListenAlso are more addresses serving the same, e.g. ":80" so that browsers
	// need no port in the address; one that cannot be opened is skipped with a warning.
	ListenAlso []string `yaml:"listen_also"`
	DataDir    string   `yaml:"data_dir"` // the farm data folder: database, projects, media, backups, logs
	Hostname   string   `yaml:"hostname"` // advertised over mDNS as <hostname>.local; empty disables mDNS
	RawLog     bool     `yaml:"raw_log"`  // write every raw printer message to data_dir/raw/<id>_<day>.jsonl (kept 7 days)
	// MediaDir overrides the folder for videos collected from the printers (default data_dir/media).
	MediaDir   string     `yaml:"media_dir"`
	AfterPrint AfterPrint `yaml:"after_print"`
	// Slicers used to slice projects automatically; empty = the usual install path.
	Slicers Slicers `yaml:"slicers"`
	// FFmpeg decodes the camera video of some printers; empty = PATH or the usual install folders.
	FFmpeg   string           `yaml:"ffmpeg"`
	Printers []printer.Config `yaml:"printers"`
}

// Slicers are the slicer programs on the server computer.
type Slicers struct {
	BambuStudio string `yaml:"bambu_studio"` // e.g. C:/Program Files/Bambu Studio/bambu-studio.exe
	OrcaSlicer  string `yaml:"orca_slicer"`  // e.g. C:/Program Files/OrcaSlicer/orca-slicer.exe
}

// AfterPrint controls the cleanup of the printer storage after each print.
type AfterPrint struct {
	// CollectVideos moves recordings and timelapses made during the print to MediaDir.
	CollectVideos bool `yaml:"collect_videos"`
	// DeleteFile deletes the print file from the printer after a successful print
	// (kept after a failed or cancelled print so it can be printed again).
	DeleteFile bool `yaml:"delete_file"`
}

// Load reads and validates a YAML config file.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &Config{Listen: ":8080", ListenAlso: []string{":80"}, DataDir: "data", Hostname: "farmchestra",
		AfterPrint: AfterPrint{CollectVideos: true, DeleteFile: true}}
	if err := yaml.Unmarshal(b, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	// Relative folders are relative to the config file, not to the folder the
	// program happens to be started from.
	dir := filepath.Dir(path)
	if cfg.DataDir != "" && !filepath.IsAbs(cfg.DataDir) {
		cfg.DataDir = filepath.Join(dir, cfg.DataDir)
	}
	if cfg.MediaDir != "" && !filepath.IsAbs(cfg.MediaDir) {
		cfg.MediaDir = filepath.Join(dir, cfg.MediaDir)
	}
	return cfg, cfg.validate()
}

// Brand values understood by the server.
const (
	BrandBambu   = "bambu"
	BrandKlipper = "klipper" // any Moonraker printer (Creality K1/K2, Voron, Sovol, ...)
	BrandMock    = "mock"
)

func (c *Config) validate() error {
	ids := map[string]bool{}
	hosts := map[string]bool{}
	labels := map[string]bool{}
	for i := range c.Printers {
		p := &c.Printers[i]
		where := fmt.Sprintf("printer #%d", i+1)
		p.Host = strings.TrimSpace(p.Host)
		p.Brand = strings.ToLower(strings.TrimSpace(p.Brand))
		switch p.Brand {
		case "":
			// A Bambu printer always needs the access code from its screen.
			if p.AccessCode != "" {
				p.Brand = BrandBambu
			} else {
				p.Brand = BrandKlipper
			}
		case "creality", "moonraker":
			p.Brand = BrandKlipper
		}
		if p.Host == "" && p.Brand != BrandMock {
			return fmt.Errorf("%s: host is required", where)
		}
		if p.Brand == BrandBambu && p.AccessCode == "" {
			return fmt.Errorf("%s (%s): bambu printers need access_code", where, p.Host)
		}
		if p.ID != "" {
			if ids[p.ID] {
				return fmt.Errorf("%s: duplicate id %q", where, p.ID)
			}
			ids[p.ID] = true
		}
		if p.Host != "" {
			if hosts[p.Host] {
				return fmt.Errorf("%s: duplicate host %s", where, p.Host)
			}
			hosts[p.Host] = true
		}
		if p.Label != "" {
			if labels[p.Label] {
				return fmt.Errorf("%s: duplicate label %q", where, p.Label)
			}
			labels[p.Label] = true
		}
	}
	return nil
}

// SetDataDir rewrites the data_dir line of the config file, keeping the rest of
// the file (comments included) as it is. The line is added when missing.
func SetDataDir(path, dir string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Single quotes: YAML takes backslashes in them literally (C:\FarmData).
	value := "'" + strings.ReplaceAll(dir, "'", "''") + "'"
	lines := strings.Split(string(b), "\n")
	found := false
	for i, l := range lines {
		if !strings.HasPrefix(l, "data_dir:") {
			continue
		}
		comment := ""
		if j := strings.Index(l, " #"); j >= 0 && !strings.Contains(l[:j], "'#") {
			comment = "  " + strings.TrimLeft(l[j:], " ")
		}
		lines[i] = "data_dir: " + value + comment
		found = true
		break
	}
	if !found {
		lines = append([]string{"data_dir: " + value}, lines...)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
