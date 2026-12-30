// Package moonraker implements the driver for Klipper printers running Moonraker
// (Creality K1/K2, Voron, Sovol, Elegoo, ...). It subscribes to Klipper object
// updates over the Moonraker WebSocket (JSON-RPC) and adds Creality CFS support.
package moonraker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kuzubov/farmchestra/internal/discovery"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/rawlog"
)

const (
	defaultPort = 7125
	pingEvery   = 15 * time.Second
	pingTimeout = 10 * time.Second
	// Periodic sweep for a printer that stopped answering. A sweep runs at once,
	// whatever the time, when another farm printer answers at the old address.
	sweepEvery   = 5 * time.Minute
	httpTimeout  = 5 * time.Second
	readMaxBytes = 8 << 20
)

// Options configures a driver. All fields are optional.
type Options struct {
	RawDir     string                // raw messages go to RawDir/<id>_<day>.jsonl
	Identities printer.IdentityStore // keeps IP / MAC between restarts
	HostTaken  printer.HostCheck     // another farm printer lives at this address
}

// Driver talks to one Moonraker instance.
type Driver struct {
	cfg  printer.Config
	log  *slog.Logger
	opts Options
	http *http.Client

	outage *printer.Outage

	mu        sync.Mutex
	host      string
	mac       string
	product   string
	creality  bool
	firmware  string
	doc       map[string]any
	online    bool
	sink      printer.Sink
	raw       *rawlog.Writer
	lastSweep time.Time
	moved     chan string // addresses found by a scan started from the UI
	layers    layerIndex  // layer starts of the file being printed
	watch     watch       // runouts, errors and a pause being ended (Creality)
}

// New creates a driver.
func New(cfg printer.Config, log *slog.Logger, opts Options) *Driver {
	d := &Driver{
		cfg: cfg, log: log.With("printer", cfg.ID), opts: opts,
		http: &http.Client{Timeout: httpTimeout},
		host: cfg.Host, doc: map[string]any{}, moved: make(chan string, 1), watch: newWatch(),
	}
	d.outage = printer.NewOutage(d.log)
	return d
}

// MovedTo hands over an address a network scan found for this printer (matched
// by MAC). The driver uses it at its next reconnect, without waiting.
func (d *Driver) MovedTo(host string) {
	select {
	case d.moved <- host:
	default:
	}
}

func (d *Driver) ID() string { return d.cfg.ID }

// Run keeps a session alive until ctx is cancelled.
func (d *Driver) Run(ctx context.Context, sink printer.Sink) error {
	d.sink = sink
	d.openRawLog()
	defer func() {
		if d.raw != nil {
			d.raw.Close()
		}
	}()
	d.loadIdentity(ctx)
	// Publish what is known from the database (model, MAC) before the first connect.
	d.mu.Lock()
	st := d.buildLocked()
	d.mu.Unlock()
	sink.UpdateStatus(st)

	failures := 0
	for ctx.Err() == nil {
		err := d.session(ctx)
		d.setOnline(false)
		if ctx.Err() != nil {
			break
		}
		if d.outage.Failed(d.getHost(), err) == 1 {
			failures = 0 // it did answer since the last failure
		}
		failures++
		if failures >= 2 {
			if h, how, ok := d.relocate(ctx); ok {
				d.log.Info("printer found at new address", "from", d.getHost(), "to", h, "via", how)
				d.setHost(h)
				failures = 0
				continue
			}
		}
		wait := time.Duration(failures) * 5 * time.Second
		if wait > time.Minute {
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case h := <-d.moved:
			if h != d.getHost() {
				d.log.Info("printer found at new address", "from", d.getHost(), "to", h, "via", "scan")
				d.setHost(h)
				failures = 0
			}
		}
	}
	return nil
}

// --- JSON-RPC ---

type rpcMsg struct {
	ID     int             `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (d *Driver) session(ctx context.Context) error {
	host := d.getHost()
	ident, err := d.fetchIdentity(ctx, host)
	if err != nil {
		return err
	}
	d.mu.Lock()
	known := d.mac
	d.mu.Unlock()
	if known != "" && ident.mac != "" && ident.mac != known {
		return fmt.Errorf("a different printer answers at %s (mac %s, expected %s)", host, ident.mac, known)
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, _, err := websocket.Dial(sctx, fmt.Sprintf("ws://%s:%d/websocket", host, defaultPort), nil)
	if err != nil {
		return fmt.Errorf("websocket: %w", err)
	}
	defer c.CloseNow()
	c.SetReadLimit(readMaxBytes)

	d.mu.Lock()
	if ident.mac != "" {
		d.mac = ident.mac
	}
	d.product, d.creality, d.firmware = ident.product, ident.creality, ident.firmware
	d.mu.Unlock()

	nextID := 0
	send := func(method string, params any) (int, error) {
		nextID++
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params, "id": nextID})
		wctx, wcancel := context.WithTimeout(sctx, 10*time.Second)
		defer wcancel()
		return nextID, c.Write(wctx, websocket.MessageText, b)
	}
	subscribe := func() (int, error) {
		objs := map[string]any{}
		for _, o := range d.availableObjects(sctx, host) {
			objs[o] = nil
		}
		return send("printer.objects.subscribe", map[string]any{"objects": objs})
	}
	subID, err := subscribe()
	if err != nil {
		return err
	}

	// Keep-alive: a powered-off printer never closes the TCP connection itself.
	pingErr := make(chan error, 1)
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				pctx, pcancel := context.WithTimeout(sctx, pingTimeout)
				err := c.Ping(pctx)
				pcancel()
				if err != nil {
					pingErr <- fmt.Errorf("ping: %w", err)
					cancel()
					return
				}
			}
		}
	}()

	d.log.Info("moonraker connected", "host", host, "product", ident.product, "mac", ident.mac)
	saved := false
	for {
		_, data, err := c.Read(sctx)
		if err != nil {
			select {
			case perr := <-pingErr:
				return perr
			default:
			}
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("read: %w", err)
		}
		d.writeRaw(data)
		var m rpcMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch {
		case m.ID == subID && m.Error != nil:
			return fmt.Errorf("subscribe: %s", m.Error.Message)
		case m.ID == subID:
			var r struct {
				Status map[string]any `json:"status"`
			}
			if json.Unmarshal(m.Result, &r) == nil {
				d.applyDelta(r.Status, true)
			}
			if !saved {
				saved = true
				d.saveIdentity(ctx, host)
			}
		case m.Method == "notify_status_update":
			var params []json.RawMessage
			if json.Unmarshal(m.Params, &params) == nil && len(params) > 0 {
				var delta map[string]any
				if json.Unmarshal(params[0], &delta) == nil {
					d.applyDelta(delta, false)
				}
			}
		case m.Method == "notify_gcode_response":
			var lines []string
			if json.Unmarshal(m.Params, &lines) == nil {
				d.gcodeResponse(lines)
			}
		case m.Method == "notify_klippy_ready":
			// Klipper restarted: objects may have changed, subscribe again.
			if subID, err = subscribe(); err != nil {
				return err
			}
		case m.Method == "notify_klippy_shutdown", m.Method == "notify_klippy_disconnected":
			state := strings.TrimPrefix(m.Method, "notify_klippy_")
			d.applyDelta(map[string]any{"webhooks": map[string]any{"state": state, "state_message": "Klipper " + state}}, false)
		}
	}
}

func (d *Driver) applyDelta(delta map[string]any, full bool) {
	d.mu.Lock()
	if full {
		d.doc = map[string]any{}
	}
	merge(d.doc, delta)
	d.watch.observe(d.doc, time.Now())
	d.online = true
	st := d.buildLocked()
	d.mu.Unlock()
	d.outage.Back()
	d.sink.UpdateStatus(st)
}

// gcodeResponse reads the printer's console for errors with a code.
func (d *Driver) gcodeResponse(lines []string) {
	d.mu.Lock()
	found := false
	for _, l := range lines {
		if d.watch.message(l, d.doc, time.Now()) {
			found = true
			d.log.Warn("printer error", "msg", l)
		}
	}
	st := d.buildLocked()
	d.mu.Unlock()
	if found {
		d.sink.UpdateStatus(st)
	}
}

// availableObjects returns the wanted objects this printer actually has.
func (d *Driver) availableObjects(ctx context.Context, host string) []string {
	var r struct {
		Result struct {
			Objects []string `json:"objects"`
		} `json:"result"`
	}
	if err := d.getJSON(ctx, host, "/printer/objects/list", &r); err != nil || len(r.Result.Objects) == 0 {
		return []string{"webhooks", "print_stats", "display_status", "virtual_sdcard", "extruder", "heater_bed"}
	}
	have := map[string]bool{}
	for _, o := range r.Result.Objects {
		have[o] = true
	}
	var out []string
	for _, o := range wantedObjects {
		if have[o] {
			out = append(out, o)
		}
	}
	return out
}

// Command implements printer.Commander.
func (d *Driver) Command(ctx context.Context, a printer.Action) error {
	d.mu.Lock()
	online := d.online
	host := d.host
	_, hasLED := d.doc["output_pin LED"]
	resuming := d.watch.resuming
	d.mu.Unlock()
	if !online {
		return printer.ErrOffline
	}
	if a == printer.ActionResume && resuming {
		return &printer.RejectedError{Reason: "it is resuming already"}
	}
	var p string
	switch a {
	case printer.ActionPause:
		p = "/printer/print/pause"
	case printer.ActionResume:
		p = "/printer/print/resume"
	case printer.ActionStop:
		p = "/printer/print/cancel"
	case printer.ActionLightOn, printer.ActionLightOff:
		if !hasLED {
			return printer.ErrUnsupported
		}
		v := "1"
		if a == printer.ActionLightOff {
			v = "0"
		}
		p = "/printer/gcode/script?script=" + url.QueryEscape("SET_PIN PIN=LED VALUE="+v)
	default:
		return printer.ErrUnsupported
	}

	// Moonraker answers when the printer is done with it: a K2 takes 15 s to
	// pause and 2 minutes to resume. A refusal comes at once, so only that is
	// waited for; the request itself is not cut off.
	done := make(chan error, 1)
	go func() {
		err := d.post(host, p)
		if err != nil {
			d.log.Warn("command failed", "path", p, "err", err)
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(httpTimeout):
	case <-ctx.Done():
	}
	return printer.ErrNoAck
}

// commandTimeout is how long a printer may take to carry out a command.
const commandTimeout = 10 * time.Minute

func (d *Driver) post(host, p string) error {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://%s:%d%s", host, defaultPort, p), nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return printer.ErrOffline
	}
	defer resp.Body.Close()
	d.log.Info("command sent", "path", p, "status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error.Message == "" {
			e.Error.Message = resp.Status
		}
		return &printer.RejectedError{Reason: e.Error.Message}
	}
	return nil
}

// --- identity ---

type identity struct {
	mac, hostname, product, firmware string
	creality                         bool
}

func (d *Driver) fetchIdentity(ctx context.Context, host string) (identity, error) {
	var id identity
	var sys struct {
		Result struct {
			SystemInfo struct {
				Network map[string]struct {
					MAC string `json:"mac_address"`
					IPs []struct {
						Family  string `json:"family"`
						Address string `json:"address"`
					} `json:"ip_addresses"`
				} `json:"network"`
			} `json:"system_info"`
		} `json:"result"`
	}
	if err := d.getJSON(ctx, host, "/machine/system_info", &sys); err != nil {
		return id, err
	}
	for _, n := range sys.Result.SystemInfo.Network {
		for _, ip := range n.IPs {
			if ip.Address == host || id.mac == "" {
				id.mac = discovery.NormalizeMAC(n.MAC)
			}
		}
	}
	var info struct {
		Result struct {
			Hostname        string `json:"hostname"`
			SoftwareVersion string `json:"software_version"`
		} `json:"result"`
	}
	if err := d.getJSON(ctx, host, "/printer/info", &info); err == nil {
		id.hostname = info.Result.Hostname
		id.product, id.creality = productName(info.Result.Hostname)
		id.firmware = info.Result.SoftwareVersion
	}
	return id, nil
}

func (d *Driver) getJSON(ctx context.Context, host, p string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d%s", host, defaultPort, p), nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: http %d", p, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func (d *Driver) loadIdentity(ctx context.Context) {
	if d.opts.Identities == nil {
		return
	}
	id, ok, err := d.opts.Identities.LoadIdentity(ctx, d.cfg.ID)
	if err != nil || !ok {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.mac = id.MAC
	d.product = id.Model
	d.creality = strings.HasPrefix(id.Model, "Creality")
	if id.IP != "" && id.ConfigHost == d.cfg.Host {
		d.host = id.IP
	}
	d.log.Info("identity loaded", "ip", d.host, "mac", d.mac)
}

func (d *Driver) saveIdentity(ctx context.Context, host string) {
	if d.opts.Identities == nil {
		return
	}
	d.mu.Lock()
	id := printer.Identity{IP: host, MAC: d.mac, ConfigHost: d.cfg.Host, Model: d.product, Firmware: d.firmware, UpdatedAt: time.Now()}
	d.mu.Unlock()
	if err := d.opts.Identities.SaveIdentity(ctx, d.cfg.ID, id); err != nil {
		d.log.Error("save identity", "err", err)
	}
}

// relocate finds the printer by its MAC: first in the ARP cache, then by sweeping
// the local subnets for Moonraker and asking each one for its MAC.
func (d *Driver) relocate(ctx context.Context) (string, string, bool) {
	host := d.getHost()
	d.mu.Lock()
	mac := d.mac
	d.mu.Unlock()
	if mac == "" {
		return "", "", false
	}
	check := func(ip string) bool {
		id, err := d.fetchIdentity(ctx, ip)
		return err == nil && id.mac == mac
	}
	if ip := discovery.IPForMAC(ctx, mac); ip != "" && ip != host && check(ip) {
		return ip, "arp", true
	}

	taken := d.opts.HostTaken != nil && d.opts.HostTaken(host, d.cfg.ID)
	d.mu.Lock()
	if !taken && time.Since(d.lastSweep) < sweepEvery {
		d.mu.Unlock()
		return "", "", false
	}
	d.lastSweep = time.Now()
	d.mu.Unlock()

	for _, ip := range discovery.Sweep(ctx, defaultPort, 500*time.Millisecond) {
		if ip != host && check(ip) {
			return ip, "sweep", true
		}
	}
	return "", "", false
}

// --- state helpers ---

func (d *Driver) getHost() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.host
}

func (d *Driver) setHost(h string) {
	d.mu.Lock()
	d.host = h
	d.mu.Unlock()
}

func (d *Driver) setOnline(v bool) {
	d.mu.Lock()
	changed := d.online != v
	d.online = v
	st := d.buildLocked()
	d.mu.Unlock()
	if changed && d.sink != nil {
		d.sink.UpdateStatus(st)
	}
}

func (d *Driver) buildLocked() printer.Status {
	st := printer.NewStatus(d.cfg)
	st.Host = d.host
	st.MAC = d.mac
	st.ProductName = d.product
	st.Firmware = d.firmware
	if d.creality {
		st.Brand = "creality"
		st.CameraPlate = true // the bed is moved into the camera's view (PresentPlate)
	}
	st.UpdatedAt = time.Now()
	applyStatus(d.doc, &st)
	d.fixLayers(&st)
	d.watch.apply(&st, st.UpdatedAt)
	st.ErrorsKnown = d.online && d.creality
	st.Online = d.online
	if !d.online {
		st.State = printer.StateOffline
	}
	return st
}

// --- raw log ---

func (d *Driver) openRawLog() {
	w, err := rawlog.Open(d.opts.RawDir, d.cfg.ID)
	if err != nil {
		d.log.Warn("raw log disabled", "err", err)
		return
	}
	d.raw = w
}

func (d *Driver) writeRaw(payload []byte) {
	if d.raw == nil || !json.Valid(payload) {
		return
	}
	line, err := json.Marshal(struct {
		TS      time.Time       `json:"ts"`
		Payload json.RawMessage `json:"payload"`
	}{time.Now(), payload})
	if err != nil {
		return
	}
	d.raw.Write(line)
}
