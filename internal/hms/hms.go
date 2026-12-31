// Package hms decodes Bambu Lab HMS (health management) and print error codes
// using Bambu's public code catalog, and assigns each code an importance level.
//
// The catalog is Bambu Lab's text and is not part of Farmchestra. The farm never
// gets it by itself: a person presses the button for it (Download), or saves it
// on a computer with internet and imports it (Import); it is then kept in the
// data directory. Without it a code is shown with a link to Bambu's wiki. Codes
// change only with new firmware. The texts of Creality printers: creality.go.
package hms

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Level is how important a code is for the farm.
type Level string

const (
	Critical Level = "critical" // needs attention now
	Warning  Level = "warning"  // should be handled
	Info     Level = "info"     // reminder, no action needed
	Ignore   Level = "ignore"   // hidden and produces no events
)

// Valid reports whether l is a known level.
func (l Level) Valid() bool {
	switch l {
	case Critical, Warning, Info, Ignore:
		return true
	}
	return false
}

const (
	// DownloadURL is Bambu's catalog. It is fetched only when a person presses
	// the button (Download), or saved on another computer and imported.
	DownloadURL = "https://e.bambulab.com/query.php?lang=en"
	catalogFile = "hms_en.json"
	wikiURL     = "https://wiki.bambulab.com/en/x1/troubleshooting/hmscode/"
)

// Catalog maps codes to descriptions. Safe for concurrent use.
type Catalog struct {
	log *slog.Logger
	dir string

	mu     sync.RWMutex
	ver    int64
	src    string            // "imported", or "" when there is no catalog
	hms    map[string]string // 16 hex digits, no separators
	errors map[string]string // 8 hex digits

	creality crealityTexts
}

type rawCatalog struct {
	Result int `json:"result"`
	Data   struct {
		DeviceHMS   rawSection `json:"device_hms"`
		DeviceError rawSection `json:"device_error"`
	} `json:"data"`
}

type rawSection struct {
	Ver int64 `json:"ver"`
	En  []struct {
		Ecode string `json:"ecode"`
		Intro string `json:"intro"`
	} `json:"en"`
}

func parse(b []byte) (ver int64, hms, errs map[string]string, err error) {
	var r rawCatalog
	if err = json.Unmarshal(b, &r); err != nil {
		return
	}
	if len(r.Data.DeviceHMS.En) == 0 {
		err = fmt.Errorf("catalog has no HMS entries")
		return
	}
	hms = make(map[string]string, len(r.Data.DeviceHMS.En))
	for _, e := range r.Data.DeviceHMS.En {
		if t := strings.TrimSpace(e.Intro); t != "" {
			hms[strings.ToUpper(e.Ecode)] = t
		}
	}
	errs = make(map[string]string, len(r.Data.DeviceError.En))
	for _, e := range r.Data.DeviceError.En {
		if t := strings.TrimSpace(e.Intro); t != "" {
			errs[strings.ToUpper(e.Ecode)] = t
		}
	}
	return r.Data.DeviceHMS.Ver, hms, errs, nil
}

// Load returns the catalog imported into dataDir; an empty one when there is none.
func Load(log *slog.Logger, dataDir string) *Catalog {
	c := &Catalog{log: log, dir: dataDir}
	if b, err := os.ReadFile(filepath.Join(dataDir, catalogFile)); err == nil {
		c.set(b, "imported")
	}
	c.loadCreality()
	log.Info("hms catalog loaded", "version", c.Version(), "codes", c.size())
	return c
}

func gunzip(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(zr, 64<<20))
}

// set installs catalog data when it is newer than the current one.
func (c *Catalog) set(b []byte, src string) bool {
	ver, hms, errs, err := parse(b)
	if err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ver <= c.ver {
		return false
	}
	c.ver, c.hms, c.errors, c.src = ver, hms, errs, src
	return true
}

// CatalogInfo describes the catalog in use.
type CatalogInfo struct {
	Version     int64  `json:"version"`
	Codes       int    `json:"codes"`
	Source      string `json:"source"` // "imported", or "" when there is no catalog yet
	DownloadURL string `json:"download_url"`
}

// Info describes the catalog in use.
func (c *Catalog) Info() CatalogInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return CatalogInfo{Version: c.ver, Codes: len(c.hms) + len(c.errors), Source: c.src, DownloadURL: DownloadURL}
}

// ErrNotNewer is returned by Import for a catalog that is not newer than the one in use.
var ErrNotNewer = fmt.Errorf("this catalog is not newer than the one in use")

// Import installs a catalog file (Bambu's JSON as saved from DownloadURL, or
// gzipped) when it is newer than the one in use, and keeps it in the data
// directory. The script with Creality's table (CrealityPage) is taken too.
func (c *Catalog) Import(b []byte) error {
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		var err error
		if b, err = gunzip(b); err != nil {
			return fmt.Errorf("the file is not a readable gzip file: %w", err)
		}
	}
	ver, _, _, err := parse(b)
	if err != nil {
		if t, err := parseCreality(b); err == nil {
			return c.installCreality(t, "")
		}
		return fmt.Errorf("the file is not an error code catalog of Bambu or Creality: %w", err)
	}
	if ver <= c.Version() {
		return fmt.Errorf("%w (file %d, in use %d)", ErrNotNewer, ver, c.Version())
	}
	if err := c.write(catalogFile, b); err != nil {
		return err
	}
	c.set(b, "imported")
	c.log.Info("hms catalog imported", "version", c.Version(), "codes", c.size())
	return nil
}

// write keeps a file in the data directory.
func (c *Catalog) write(name string, b []byte) error {
	tmp := filepath.Join(c.dir, name+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(c.dir, name)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (c *Catalog) size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.hms) + len(c.errors)
}

// Version is the catalog version (Bambu's timestamp-like number).
func (c *Catalog) Version() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ver
}

func compact(code string) string {
	return strings.ToUpper(strings.ReplaceAll(code, "_", ""))
}

// HMSText describes an HMS code like "0500_0100_0003_0004"; "" when unknown.
func (c *Catalog) HMSText(code string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hms[compact(code)]
}

// ErrorText describes a print error code like "0500_C010"; "" when unknown.
func (c *Catalog) ErrorText(code string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.errors[compact(code)]
}

// DefaultLevel derives the level from the severity group of an HMS code
// (third group: 1 fatal, 2 serious, 3 common, 4 info). Critical means the print
// stops; "serious" codes (e.g. a loose belt) do not stop it and are warnings:
// something to do after the print.
func DefaultLevel(code string) Level {
	switch code {
	case "0300_400C", "0500_400E":
		// "The task was canceled": a person stopped the print. The printer keeps
		// saying it until the next print; the stopped print is shown by the job.
		return Info
	}
	parts := strings.Split(code, "_")
	if len(parts) != 4 {
		return Critical // print errors and unknown formats
	}
	if backupSwitch(parts) {
		return Info
	}
	switch parts[2] {
	case "0001":
		return Critical
	case "0002", "0003":
		return Warning
	default:
		return Info
	}
}

// backupSwitch: "AMS A Slot 1 filament has run out and automatically switched
// to the slot with the same filament" (07uu_2s00_0003_0002 for AMS u slot s,
// 18uu_2000_0003_0002 for AMS-HT u). The owner links spools in the AMS on
// purpose so a long print runs through several of them: the printer goes on,
// nothing is to be done.
func backupSwitch(p []string) bool {
	if p[2] != "0003" || p[3] != "0002" || len(p[0]) != 4 || len(p[1]) != 4 {
		return false
	}
	switch p[0][:2] {
	case "07":
		return p[1][0] == '2' && p[1][1] >= '0' && p[1][1] <= '3' && p[1][2:] == "00"
	case "18":
		return p[1] == "2000"
	}
	return false
}

// WikiURL is Bambu's wiki article for an HMS code.
func WikiURL(code string) string {
	if strings.Count(code, "_") != 3 {
		return ""
	}
	return wikiURL + code
}
