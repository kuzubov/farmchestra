package moonraker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Upload implements printer.Launcher: the file goes to the gcodes root over the
// Moonraker file API.
func (d *Driver) Upload(ctx context.Context, name string, r io.Reader, size int64, progress func(int64)) (string, error) {
	if strings.ContainsAny(name, "/\\") || name == "" {
		return "", fmt.Errorf("bad file name %q", name)
	}
	host, err := d.storageHost()
	if err != nil {
		return "", err
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	cr := &printer.CountingReader{R: r, Progress: progress}
	go func() {
		part, err := mw.CreateFormFile("file", name)
		if err == nil {
			_, err = io.Copy(part, cr)
		}
		if err == nil {
			err = mw.WriteField("root", "gcodes")
		}
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("http://%s:%d/server/files/upload", host, defaultPort), pr)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req) // no client timeout: ctx bounds the transfer
	if err != nil {
		return "", fmt.Errorf("upload to the printer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("upload to the printer: %s", moonrakerError(resp))
	}
	if size > 0 && cr.N != size {
		return "", fmt.Errorf("upload to the printer: sent %d of %d bytes", cr.N, size)
	}
	d.log.Info("file uploaded", "path", "/"+name, "bytes", cr.N)
	return "/" + name, nil
}

// StartPrint implements printer.Launcher. Moonraker prints the file as it is:
// the filament slots are the ones the G-code asks for.
func (d *Driver) StartPrint(ctx context.Context, req printer.StartRequest) error {
	d.mu.Lock()
	online, host := d.online, d.host
	d.mu.Unlock()
	if !online {
		return printer.ErrOffline
	}
	name := strings.TrimPrefix(req.Path, "/")
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("http://%s:%d/printer/print/start?filename=%s", host, defaultPort, url.QueryEscape(name)), nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(hr)
	if err != nil {
		return printer.ErrOffline
	}
	defer resp.Body.Close()
	d.log.Info("print start sent", "file", name, "status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		return &printer.RejectedError{Reason: moonrakerError(resp)}
	}
	return nil
}

func moonrakerError(resp *http.Response) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&e)
	if e.Error.Message == "" {
		return resp.Status
	}
	return e.Error.Message
}
