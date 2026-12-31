// Package bambu implements the Bambu Lab LAN driver (MQTT over TLS on port 8883).
package bambu

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/kuzubov/farmchestra/internal/discovery"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/rawlog"
)

const (
	mqttPort = 8883
	mqttUser = "bblp"
	// Full status refresh interval. Bambu advises against frequent pushall on
	// P1/A1, so keep this conservative.
	pushallEvery = 5 * time.Minute
	// A connected printer must send a report within this time, otherwise we are
	// probably talking to a different printer (IP addresses swapped) or the
	// access code / serial is wrong.
	firstReportTimeout = 20 * time.Second
	// How long to wait for an SSDP announcement to learn the serial of a new printer.
	serialWait = 20 * time.Second
	// Minimum time between subnet sweeps of one driver. A sweep runs at once,
	// whatever the time, when another farm printer answers at the old address.
	sweepEvery = 5 * time.Minute
)

var errNoReport = errors.New("no report from printer (wrong printer at this address, wrong serial or access code?)")

// Options configures a driver. All fields are optional.
type Options struct {
	RawDir     string                // raw messages go to RawDir/<id>_<day>.jsonl
	Registry   *Registry             // SSDP announcements, used to learn serials and find moved printers
	Identities printer.IdentityStore // keeps serial / IP / MAC between restarts
	HostTaken  printer.HostCheck     // another farm printer lives at this address
}

// Driver talks to one Bambu printer in LAN mode.
type Driver struct {
	cfg  printer.Config
	log  *slog.Logger
	opts Options

	outage *printer.Outage

	mu          sync.Mutex
	bedVerdict  chan bool // waits for the end of a bed check (CheckBed)
	host        string    // current address, may differ from cfg.Host after relocation
	serial      string    // known or detected serial, empty until known
	mac         string
	product     string // last known model name, shown while the printer is offline
	doc         map[string]any
	start       *startCmd // how the last print was started, nil when not seen
	online      bool
	sink        printer.Sink
	raw         *rawlog.Writer
	firstReport chan struct{} // closed on the first report of the current session
	lastSweep   time.Time
	moved       chan string         // addresses found by a scan started from the UI
	client      mqtt.Client         // current connection, nil when disconnected
	pending     map[string]chan ack // command replies awaited, by sequence_id

	ftpMu sync.Mutex // one storage (FTP) session at a time
}

// New creates a driver.
func New(cfg printer.Config, log *slog.Logger, opts Options) *Driver {
	d := &Driver{cfg: cfg, log: log.With("printer", cfg.ID), opts: opts, host: cfg.Host, doc: map[string]any{},
		moved: make(chan string, 1)}
	d.outage = printer.NewOutage(d.log)
	if validSerial(cfg.Serial) {
		d.serial = cfg.Serial
	}
	return d
}

func (d *Driver) ID() string { return d.cfg.ID }

// MovedTo hands over an address a network scan found for this printer (matched
// by serial or MAC). The driver uses it at its next reconnect, without waiting.
func (d *Driver) MovedTo(host string) {
	select {
	case d.moved <- host:
	default:
	}
}

// Run keeps a session with the printer alive until ctx is cancelled, finding the
// printer again on the network when its address changes.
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
		if d.getSerial() == "" && d.opts.Registry != nil {
			if a, ok := d.opts.Registry.WaitByIP(ctx, d.getHost(), serialWait); ok {
				d.setSerial(a.Serial, "ssdp")
			}
		}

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
			if newHost, how, ok := d.relocate(ctx); ok {
				d.log.Info("printer found at new address", "from", d.getHost(), "to", newHost, "via", how)
				d.setHost(newHost)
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

// session runs one MQTT connection and returns when it ends.
func (d *Driver) session(ctx context.Context) error {
	host, serial := d.getHost(), d.getSerial()
	lost := make(chan error, 1)
	first := make(chan struct{})
	d.mu.Lock()
	d.firstReport = first
	d.mu.Unlock()

	topic := reportTopicAll
	if serial != "" {
		topic = "device/" + serial + "/report"
	}

	opts := mqtt.NewClientOptions().
		AddBroker(fmt.Sprintf("ssl://%s:%d", host, mqttPort)).
		SetClientID("farmchestra-" + randHex(6)).
		SetUsername(mqttUser).
		SetPassword(d.cfg.AccessCode).
		SetTLSConfig(&tls.Config{InsecureSkipVerify: true}). // the printer uses a self-signed certificate
		SetKeepAlive(30 * time.Second).
		SetPingTimeout(10 * time.Second).
		SetConnectTimeout(10 * time.Second).
		SetAutoReconnect(false).
		SetOrderMatters(false)
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		tok := c.Subscribe(topic, 0, d.onMessage)
		if !tok.WaitTimeout(10*time.Second) || tok.Error() != nil {
			select {
			case lost <- fmt.Errorf("subscribe %s: %v", topic, tok.Error()):
			default:
			}
			return
		}
		d.requestVersion(c)
		d.pushall(c)
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		select {
		case lost <- err:
		default:
		}
	})

	client := mqtt.NewClient(opts)
	tok := client.Connect()
	if !tok.WaitTimeout(15 * time.Second) {
		client.Disconnect(0)
		return fmt.Errorf("connect %s: timeout", host)
	}
	if err := tok.Error(); err != nil {
		return fmt.Errorf("connect %s: %w", host, err)
	}
	d.mu.Lock()
	d.client = client
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.client = nil
		d.mu.Unlock()
		client.Disconnect(250)
	}()
	d.log.Info("mqtt connected", "host", host, "topic", topic)

	select {
	case <-first:
		d.saveIdentity(ctx)
	case err := <-lost:
		return err
	case <-ctx.Done():
		return nil
	case <-time.After(firstReportTimeout):
		return errNoReport
	}

	t := time.NewTicker(pushallEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-lost:
			return err
		case <-t.C:
			d.pushall(client)
		}
	}
}

func (d *Driver) request(c mqtt.Client, payload string) {
	serial := d.getSerial()
	if serial == "" {
		return // sent as soon as the first report reveals the serial
	}
	c.Publish("device/"+serial+"/request", 0, false, payload)
}

func (d *Driver) pushall(c mqtt.Client) {
	d.request(c, `{"pushing":{"sequence_id":"0","command":"pushall","version":1,"push_target":1}}`)
}

func (d *Driver) requestVersion(c mqtt.Client) {
	d.request(c, `{"info":{"sequence_id":"1","command":"get_version"}}`)
}

func (d *Driver) onMessage(c mqtt.Client, m mqtt.Message) {
	payload := m.Payload()
	var delta map[string]any
	if err := json.Unmarshal(payload, &delta); err != nil {
		d.log.Debug("bad json from printer", "err", err)
		return
	}
	d.writeRaw(m.Topic(), payload)
	d.handleAcks(delta)

	if serial := serialFromTopic(m.Topic()); serial != "" && serial != d.getSerial() {
		d.setSerial(serial, "mqtt")
		d.requestVersion(c)
		d.pushall(c)
	}

	d.mu.Lock()
	merge(d.doc, delta)
	if s := readStart(delta); s != nil {
		d.start = s
	}
	if found, ok := readBedVerdict(delta); ok && d.bedVerdict != nil {
		select {
		case d.bedVerdict <- found:
		default:
		}
	}
	d.online = true
	first := d.firstReport
	d.firstReport = nil
	st := d.buildLocked()
	d.mu.Unlock()
	if first != nil {
		d.outage.Back()
		close(first)
	}
	d.sink.UpdateStatus(st)
}

// --- identity and relocation ---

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
	if d.serial == "" && validSerial(id.Serial) {
		d.serial = id.Serial
	}
	d.mac = id.MAC
	d.product = id.Model
	// Use the last known address unless the user changed the host in the config.
	if id.IP != "" && id.ConfigHost == d.cfg.Host {
		d.host = id.IP
	}
	d.log.Info("identity loaded", "serial", d.serial, "ip", d.host, "mac", d.mac)
}

func (d *Driver) saveIdentity(ctx context.Context) {
	host := d.getHost()
	mac := discovery.MACForIP(ctx, host)
	d.mu.Lock()
	if mac != "" {
		d.mac = mac
	}
	var vs printer.Status
	applyVersion(d.doc, &vs)
	id := printer.Identity{
		Serial: d.serial, IP: host, MAC: d.mac, ConfigHost: d.cfg.Host,
		Model: vs.ProductName, Firmware: vs.Firmware, UpdatedAt: time.Now(),
	}
	st := d.buildLocked()
	d.mu.Unlock()
	d.sink.UpdateStatus(st)

	if d.opts.Identities != nil {
		if err := d.opts.Identities.SaveIdentity(ctx, d.cfg.ID, id); err != nil {
			d.log.Error("save identity", "err", err)
		}
	}
}

// relocate looks for the printer at another address: SSDP announcements first,
// then the MAC in the ARP cache, then a sweep of the local subnet.
func (d *Driver) relocate(ctx context.Context) (string, string, bool) {
	host, serial := d.getHost(), d.getSerial()
	d.mu.Lock()
	mac := d.mac
	d.mu.Unlock()

	if r := d.opts.Registry; r != nil && serial != "" {
		if a, ok := r.BySerial(serial); ok && a.IP != host && time.Since(a.SeenAt) < 30*time.Minute {
			return a.IP, "ssdp", true
		}
	}
	if mac != "" {
		if ip := discovery.IPForMAC(ctx, mac); ip != "" && ip != host {
			return ip, "arp", true
		}
	}

	taken := d.opts.HostTaken != nil && d.opts.HostTaken(host, d.cfg.ID)
	d.mu.Lock()
	if !taken && time.Since(d.lastSweep) < sweepEvery {
		d.mu.Unlock()
		return "", "", false
	}
	d.lastSweep = time.Now()
	d.mu.Unlock()

	cands := sharedSweep(ctx)
	if mac != "" {
		if ip := discovery.IPForMAC(ctx, mac); ip != "" && ip != host {
			return ip, "sweep+arp", true
		}
	}
	if serial == "" {
		return "", "", false
	}
	for _, c := range cands {
		if c == host {
			continue
		}
		if r := d.opts.Registry; r != nil {
			if a, ok := r.ByIP(c); ok && a.Serial != serial {
				continue // another known printer lives there
			}
		}
		if probe(ctx, c, d.cfg.AccessCode, serial) {
			return c, "sweep+probe", true
		}
	}
	return "", "", false
}

var (
	sweepMu    sync.Mutex
	sweepAt    time.Time
	sweepHosts []string
)

// sharedSweep scans the local subnets for open MQTT ports, at most once per minute
// for all drivers together.
func sharedSweep(ctx context.Context) []string {
	sweepMu.Lock()
	defer sweepMu.Unlock()
	if time.Since(sweepAt) < time.Minute {
		return sweepHosts
	}
	sweepHosts = discovery.Sweep(ctx, mqttPort, 500*time.Millisecond)
	sweepAt = time.Now()
	return sweepHosts
}

// probe checks whether the printer with serial answers at host.
func probe(ctx context.Context, host, accessCode, serial string) bool {
	got := make(chan struct{}, 1)
	opts := mqtt.NewClientOptions().
		AddBroker(fmt.Sprintf("ssl://%s:%d", host, mqttPort)).
		SetClientID("farmchestra-probe-" + randHex(4)).
		SetUsername(mqttUser).
		SetPassword(accessCode).
		SetTLSConfig(&tls.Config{InsecureSkipVerify: true}).
		SetConnectTimeout(5 * time.Second).
		SetAutoReconnect(false)
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		c.Subscribe("device/"+serial+"/report", 0, func(mqtt.Client, mqtt.Message) {
			select {
			case got <- struct{}{}:
			default:
			}
		})
		c.Publish("device/"+serial+"/request", 0, false, `{"pushing":{"sequence_id":"0","command":"pushall","version":1,"push_target":1}}`)
	})
	c := mqtt.NewClient(opts)
	tok := c.Connect()
	if !tok.WaitTimeout(8*time.Second) || tok.Error() != nil {
		c.Disconnect(0)
		return false
	}
	defer c.Disconnect(100)
	select {
	case <-got:
		return true
	case <-time.After(8 * time.Second):
		return false
	case <-ctx.Done():
		return false
	}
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

func (d *Driver) getSerial() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.serial
}

func (d *Driver) setSerial(s, source string) {
	d.mu.Lock()
	prev := d.serial
	d.serial = s
	d.mu.Unlock()
	if prev != "" && prev != s {
		d.log.Warn("serial differs from the known one", "known", prev, "actual", s, "source", source)
	} else if prev == "" {
		d.log.Info("serial detected", "serial", s, "source", source)
	}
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
	st.Serial = d.serial
	st.MAC = d.mac
	st.UpdatedAt = time.Now()
	applyReport(d.doc, &st)
	d.start.apply(d.doc, &st)
	if st.ProductName == "" {
		st.ProductName = d.product
	}
	if st.ProductName != "" && !hasChamberLight(st.ProductName) {
		st.Light = "" // reported, but there is no light
	}
	st.SeesBed = seesBed[st.ProductName]
	if st.ProductName != "" && !hasChamber(st.ProductName) {
		st.ChamberTemp = 0 // open frame: the reported value is not a measurement
	}
	st.Online = d.online
	if !d.online {
		st.State = printer.StateOffline
	} else if st.State == printer.StateOffline {
		st.State = printer.StateUnknown // connected, no report yet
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

func (d *Driver) writeRaw(topic string, payload []byte) {
	if d.raw == nil {
		return
	}
	line, err := json.Marshal(struct {
		TS      time.Time       `json:"ts"`
		Topic   string          `json:"topic"`
		Payload json.RawMessage `json:"payload"`
	}{time.Now(), topic, payload})
	if err != nil {
		return
	}
	d.raw.Write(line)
}

// --- misc ---

// The printer's broker only carries its own device, so on H2 series a wildcard
// subscription reveals the real serial from the topic of the first report.
// A series printers reject wildcard subscriptions (they drop the connection),
// which is why the serial is normally learned from SSDP before connecting.
const reportTopicAll = "device/+/report"

func serialFromTopic(topic string) string {
	parts := strings.Split(topic, "/")
	if len(parts) == 3 && parts[0] == "device" && validSerial(parts[1]) {
		return parts[1]
	}
	return ""
}

func validSerial(s string) bool { return s != "" && s != "0" }

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
