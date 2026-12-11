package moonraker

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Info is what a Moonraker printer tells about itself before it is added.
type Info struct {
	Host     string `json:"host"`
	MAC      string `json:"mac,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	Product  string `json:"product,omitempty"`
	Firmware string `json:"firmware,omitempty"`
}

// Probe asks the Moonraker API at host who it is.
func Probe(ctx context.Context, host string) (Info, error) {
	d := &Driver{log: slog.New(slog.DiscardHandler), http: &http.Client{Timeout: 4 * time.Second}, cfg: printer.Config{Host: host}}
	id, err := d.fetchIdentity(ctx, host)
	if err != nil {
		return Info{Host: host}, err
	}
	return Info{Host: host, MAC: id.mac, Hostname: id.hostname, Product: id.product, Firmware: id.firmware}, nil
}
