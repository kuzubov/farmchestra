package hms

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ErrDownload is a download that did not work (no internet, most likely).
var ErrDownload = errors.New("the error codes could not be downloaded: is there internet on the farm computer?")

const maxCatalog = 32 << 20

// Download gets the catalog from Bambu Lab's server and installs it. This and
// DownloadCreality are the only connections to the internet in Farmchestra.
// They are made only when a person presses the button for it: never call them
// from anything that runs by itself. Nothing about the farm is sent.
// ErrNotNewer: the one in use is the newest.
func (c *Catalog) Download(ctx context.Context) error {
	return c.download(ctx, http.DefaultTransport, DownloadURL)
}

func (c *Catalog) download(ctx context.Context, rt http.RoundTripper, from string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b, err := c.fetch(ctx, rt, from, func(h string) bool { return h == "bambulab.com" || strings.HasSuffix(h, ".bambulab.com") })
	if err != nil {
		return err
	}
	return c.Import(b)
}
