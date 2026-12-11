package bambu

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/discovery"
)

// Bambu printers announce themselves every few seconds with SSDP-style NOTIFY
// messages sent to UDP port 2021 (H2 series from port 2021, A series from 1900).
// The announcement carries the serial number (USN), IP (Location), model code,
// device name and connection mode, which is all we need to find a printer again
// after its IP address changes.
const ssdpPort = 2021

// Announcement is one printer seen on the network.
type Announcement struct {
	Serial    string    `json:"serial"`
	IP        string    `json:"ip"`
	ModelCode string    `json:"model_code"` // e.g. O1D = H2D, O1S = H2S, N9 = A2L
	Name      string    `json:"name"`
	Firmware  string    `json:"firmware"`
	Connect   string    `json:"connect"` // "lan" or "cloud"
	Bind      string    `json:"bind"`
	SeenAt    time.Time `json:"seen_at"`
}

// Registry collects announcements. The zero value is not usable; use NewRegistry.
type Registry struct {
	log *slog.Logger

	mu       sync.RWMutex
	bySerial map[string]Announcement
	changed  chan struct{} // closed and replaced on every update
}

// NewRegistry creates an empty registry.
func NewRegistry(log *slog.Logger) *Registry {
	return &Registry{log: log, bySerial: map[string]Announcement{}, changed: make(chan struct{})}
}

// Listen receives announcements until ctx is cancelled.
func (r *Registry) Listen(ctx context.Context) error {
	pc, err := discovery.ListenUDPShared(ssdpPort)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		pc.Close()
	}()
	buf := make([]byte, 4096)
	for {
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		a, ok := parseNotify(buf[:n])
		if !ok {
			continue
		}
		if a.IP == "" {
			if ua, ok := addr.(*net.UDPAddr); ok {
				a.IP = ua.IP.String()
			}
		}
		r.add(a)
	}
}

func (r *Registry) add(a Announcement) {
	r.mu.Lock()
	prev, had := r.bySerial[a.Serial]
	r.bySerial[a.Serial] = a
	ch := r.changed
	r.changed = make(chan struct{})
	r.mu.Unlock()
	close(ch)
	if !had {
		r.log.Info("bambu printer seen", "serial", a.Serial, "ip", a.IP, "model", a.ModelCode, "name", a.Name)
	} else if prev.IP != a.IP {
		r.log.Info("bambu printer moved", "serial", a.Serial, "from", prev.IP, "to", a.IP)
	}
}

// BySerial returns the latest announcement of a printer.
func (r *Registry) BySerial(serial string) (Announcement, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.bySerial[serial]
	return a, ok
}

// ByIP returns the printer most recently announced at ip.
func (r *Registry) ByIP(ip string) (Announcement, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best Announcement
	found := false
	for _, a := range r.bySerial {
		if a.IP == ip && (!found || a.SeenAt.After(best.SeenAt)) {
			best, found = a, true
		}
	}
	return best, found
}

// WaitByIP waits up to timeout for an announcement from ip.
func (r *Registry) WaitByIP(ctx context.Context, ip string, timeout time.Duration) (Announcement, bool) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		r.mu.RLock()
		ch := r.changed
		r.mu.RUnlock()
		if a, ok := r.ByIP(ip); ok {
			return a, true
		}
		select {
		case <-ch:
		case <-deadline.C:
			return Announcement{}, false
		case <-ctx.Done():
			return Announcement{}, false
		}
	}
}

// All returns every printer seen, sorted by IP.
func (r *Registry) All() []Announcement {
	r.mu.RLock()
	out := make([]Announcement, 0, len(r.bySerial))
	for _, a := range r.bySerial {
		out = append(out, a)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func parseNotify(b []byte) (Announcement, bool) {
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), "NOTIFY") {
		return Announcement{}, false
	}
	h := map[string]string{}
	for sc.Scan() {
		line := sc.Text()
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		h[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	if !strings.Contains(h["nt"], "bambulab") || h["usn"] == "" {
		return Announcement{}, false
	}
	ip := h["location"]
	if net.ParseIP(ip) == nil {
		ip = ""
	}
	return Announcement{
		Serial:    h["usn"],
		IP:        ip,
		ModelCode: h["devmodel.bambu.com"],
		Name:      h["devname.bambu.com"],
		Firmware:  h["devversion.bambu.com"],
		Connect:   h["devconnect.bambu.com"],
		Bind:      h["devbind.bambu.com"],
		SeenAt:    time.Now(),
	}, true
}

// ModelName turns an SSDP model code into the product name the printer reports.
func ModelName(code string) string {
	known := map[string]string{
		"3DPrinter-X1-Carbon": "Bambu Lab X1 Carbon", "3DPrinter-X1": "Bambu Lab X1", "C13": "Bambu Lab X1E",
		"C11": "Bambu Lab P1P", "C12": "Bambu Lab P1S", "N1": "Bambu Lab A1 mini", "N2S": "Bambu Lab A1",
		"O1D": "Bambu Lab H2D", "O1S": "Bambu Lab H2S", "N9": "Bambu Lab A2L",
	}
	if n, ok := known[code]; ok {
		return n
	}
	if code == "" {
		return "Bambu Lab"
	}
	return "Bambu Lab (" + code + ")"
}
