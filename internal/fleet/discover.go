package fleet

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/config"
	"github.com/kuzubov/farmchestra/internal/discovery"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/printer/bambu"
	"github.com/kuzubov/farmchestra/internal/printer/moonraker"
)

const (
	mqttPort      = 8883 // Bambu Lab LAN MQTT
	moonrakerPort = 7125
	// SSDP announcements older than this are not offered any more.
	announceFresh = 10 * time.Minute
)

// Candidate is a printer found on the network.
type Candidate struct {
	Brand    string `json:"brand"` // bambu | klipper
	Host     string `json:"host"`
	Serial   string `json:"serial,omitempty"`
	Model    string `json:"model,omitempty"`
	Name     string `json:"name,omitempty"` // device name set on the printer
	Firmware string `json:"firmware,omitempty"`
	MAC      string `json:"mac,omitempty"`
	// Mode is the Bambu connection mode from the announcement: "lan" or "cloud".
	Mode string `json:"mode,omitempty"`
	// PrinterID and Label are set when the printer is already in the farm.
	PrinterID string `json:"printer_id,omitempty"`
	Label     string `json:"label,omitempty"`
	// MovedFrom is the old address of a farm printer that was offline and is
	// found here; its driver has been told to connect to the new address.
	MovedFrom string `json:"moved_from,omitempty"`
}

// Scan looks for printers on the local network: Bambu Lab announcements plus
// a sweep for open Bambu MQTT and Moonraker ports.
func (f *Fleet) Scan(ctx context.Context) []Candidate {
	var bambuHosts, klipperHosts []string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); bambuHosts = discovery.Sweep(ctx, mqttPort, 700*time.Millisecond) }()
	go func() { defer wg.Done(); klipperHosts = discovery.Sweep(ctx, moonrakerPort, 700*time.Millisecond) }()
	wg.Wait()

	out := f.bambuCandidates(bambuHosts)

	var mu sync.Mutex
	for _, h := range klipperHosts {
		wg.Add(1)
		go func(h string) {
			defer wg.Done()
			info, err := moonraker.Probe(ctx, h)
			if err != nil {
				return // something else listens on that port
			}
			mu.Lock()
			out = append(out, Candidate{Brand: config.BrandKlipper, Host: h, Model: info.Product,
				Name: info.Hostname, Firmware: info.Firmware, MAC: info.MAC})
			mu.Unlock()
		}(h)
	}
	wg.Wait()

	arp := discovery.ARPTable(ctx)
	for i := range out {
		if out[i].MAC == "" {
			out[i].MAC = arp[out[i].Host]
		}
	}
	f.markKnown(out)
	f.handOverMoves(out)
	sort.Slice(out, func(i, j int) bool { return ipLess(out[i].Host, out[j].Host) })
	return out
}

// bambuCandidates: printers that announced themselves recently, plus hosts with an
// open Bambu MQTT port that did not announce (serial unknown until connected).
func (f *Fleet) bambuCandidates(swept []string) []Candidate {
	var out []Candidate
	seen := map[string]bool{}
	if f.registry != nil {
		for _, a := range f.registry.All() {
			if time.Since(a.SeenAt) > announceFresh {
				continue
			}
			seen[a.IP] = true
			out = append(out, Candidate{Brand: config.BrandBambu, Host: a.IP, Serial: a.Serial,
				Model: bambu.ModelName(a.ModelCode), Name: a.Name, Firmware: a.Firmware, Mode: a.Connect})
		}
	}
	for _, h := range swept {
		if !seen[h] {
			out = append(out, Candidate{Brand: config.BrandBambu, Host: h, Model: bambu.ModelName("")})
		}
	}
	return out
}

// markKnown fills PrinterID/Label of candidates that are already in the farm.
func (f *Fleet) markKnown(list []Candidate) {
	snap := f.hub.Snapshot()
	for i := range list {
		c := &list[i]
		// Serial and MAC identify a printer; the address alone only when the
		// candidate has neither, because an offline printer's old address may
		// belong to another device now.
		for _, s := range snap {
			if (c.Serial != "" && s.Serial == c.Serial) || (c.MAC != "" && s.MAC == c.MAC) {
				c.PrinterID, c.Label = s.ID, s.Label
				break
			}
		}
		if c.PrinterID != "" || c.Serial != "" || c.MAC != "" {
			continue
		}
		for _, s := range snap {
			if s.Host == c.Host {
				c.PrinterID, c.Label = s.ID, s.Label
				break
			}
		}
	}
}

// handOverMoves tells the driver of every offline farm printer that the scan
// found at another address to connect there now.
func (f *Fleet) handOverMoves(list []Candidate) {
	snap := map[string]printer.Status{}
	for _, s := range f.hub.Snapshot() {
		snap[s.ID] = s
	}
	for i := range list {
		c := &list[i]
		s, ok := snap[c.PrinterID]
		if !ok || s.Online || s.Host == c.Host {
			continue
		}
		d, ok := f.Driver(c.PrinterID)
		if !ok {
			continue
		}
		if r, ok := d.(printer.Relocatable); ok {
			f.log.Info("scan found printer at new address", "printer", c.PrinterID, "from", s.Host, "to", c.Host)
			r.MovedTo(c.Host)
			c.MovedFrom = s.Host
		}
	}
}

// AddRequest is a printer entered by hand.
type AddRequest struct {
	Brand      string `json:"brand"`
	Host       string `json:"host"`
	AccessCode string `json:"access_code"`
	Label      string `json:"label"`
	Name       string `json:"name"`
}

// AddManual checks that the printer answers (and accepts the access code) and adds it.
func (f *Fleet) AddManual(ctx context.Context, r AddRequest) (printer.Config, error) {
	cfg := printer.Config{Brand: strings.ToLower(strings.TrimSpace(r.Brand)), Host: strings.TrimSpace(r.Host),
		AccessCode: strings.TrimSpace(r.AccessCode), Label: strings.TrimSpace(r.Label), Name: strings.TrimSpace(r.Name)}
	if cfg.Brand == "creality" || cfg.Brand == "moonraker" {
		cfg.Brand = config.BrandKlipper
	}
	if cfg.Host == "" && cfg.Brand != config.BrandMock {
		return cfg, errors.New("the IP address is required")
	}
	if err := f.checkDuplicate(cfg); err != nil {
		return cfg, err
	}
	switch cfg.Brand {
	case config.BrandBambu:
		if cfg.AccessCode == "" {
			return cfg, errors.New("Bambu Lab printers need the access code from their screen")
		}
		serial := ""
		if f.registry != nil {
			if a, ok := f.registry.ByIP(cfg.Host); ok {
				serial = a.Serial
				cfg.Model = bambu.ModelName(a.ModelCode)
			}
		}
		got, err := bambu.CheckAccess(ctx, cfg.Host, cfg.AccessCode, serial)
		if err != nil {
			return cfg, err
		}
		cfg.Serial = got
	case config.BrandKlipper:
		info, err := moonraker.Probe(ctx, cfg.Host)
		if err != nil {
			return cfg, fmt.Errorf("no Moonraker API at %s: %v", cfg.Host, err)
		}
		cfg.Model = info.Product
	case config.BrandMock:
	default:
		return cfg, fmt.Errorf("unknown brand %q (bambu or klipper)", r.Brand)
	}
	return f.Add(ctx, cfg)
}

// Attempt is the result of trying an access code on one printer.
type Attempt struct {
	Host   string `json:"host"`
	Serial string `json:"serial,omitempty"`
	Model  string `json:"model,omitempty"`
	Result string `json:"result"` // ok, wrong_code, unreachable, error
	Error  string `json:"error,omitempty"`
	// PrinterID is the id of the printer added with this code.
	PrinterID string `json:"printer_id,omitempty"`
	Label     string `json:"label,omitempty"`
}

// TryCode tries an access code on the Bambu printer at host first and, when it
// does not fit, on every other Bambu printer found on the network that is not in
// the farm yet: with several new printers it is often unclear which one on the
// shelf is which in the list. Every printer that accepts the code is added.
func (f *Fleet) TryCode(ctx context.Context, code, host string) ([]Attempt, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, errors.New("enter the access code")
	}
	cands := f.bambuCandidates(nil)
	f.markKnown(cands)
	var targets []Candidate
	for _, c := range cands {
		if c.PrinterID == "" {
			targets = append(targets, c)
		}
	}
	if host != "" && !hasHost(targets, host) {
		targets = append(targets, Candidate{Brand: config.BrandBambu, Host: host, Model: bambu.ModelName("")})
	}
	// The chosen printer first; the others only when it refused the code.
	sort.SliceStable(targets, func(i, j int) bool { return targets[i].Host == host && targets[j].Host != host })
	var attempts []Attempt
	if len(targets) > 0 && targets[0].Host == host {
		a := f.tryOne(ctx, targets[0], code)
		attempts = append(attempts, a)
		targets = targets[1:]
		if a.Result == "ok" {
			return attempts, nil
		}
	}
	res := make([]Attempt, len(targets))
	var wg sync.WaitGroup
	for i, c := range targets {
		wg.Add(1)
		go func(i int, c Candidate) {
			defer wg.Done()
			res[i] = f.tryOne(ctx, c, code)
		}(i, c)
	}
	wg.Wait()
	return append(attempts, res...), nil
}

func (f *Fleet) tryOne(ctx context.Context, c Candidate, code string) Attempt {
	a := Attempt{Host: c.Host, Serial: c.Serial, Model: c.Model}
	serial, err := bambu.CheckAccess(ctx, c.Host, code, c.Serial)
	switch {
	case errors.Is(err, bambu.ErrBadCode):
		a.Result = "wrong_code"
		return a
	case errors.Is(err, bambu.ErrUnreachable):
		a.Result = "unreachable"
		return a
	case err != nil:
		a.Result, a.Error = "error", err.Error()
		return a
	}
	a.Serial = serial
	cfg, err := f.Add(ctx, printer.Config{Brand: config.BrandBambu, Host: c.Host, Serial: serial,
		Model: c.Model, AccessCode: code})
	if err != nil {
		a.Result, a.Error = "error", err.Error()
		return a
	}
	a.Result, a.PrinterID, a.Label = "ok", cfg.ID, cfg.Label
	return a
}

func ipLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	if len(pa) != 4 || len(pb) != 4 {
		return a < b
	}
	for i := range pa {
		if len(pa[i]) != len(pb[i]) {
			return len(pa[i]) < len(pb[i])
		}
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func hasHost(list []Candidate, host string) bool {
	for _, c := range list {
		if c.Host == host {
			return true
		}
	}
	return false
}
