package hms

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type answer func(*http.Request) (*http.Response, error)

func (a answer) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

func reply(status int, body, location string) *http.Response {
	h := http.Header{}
	if location != "" {
		h.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestDownload(t *testing.T) {
	const good = `{"result":0,"data":{"device_hms":{"ver":202601010000,"en":[{"ecode":"0300180000010005","intro":"Homing failed."}]},"device_error":{"ver":1,"en":[]}}}`
	c := Load(slog.New(slog.NewTextHandler(io.Discard, nil)), t.TempDir())
	try := func(a answer) error { return c.download(context.Background(), a, DownloadURL) }

	if err := try(func(*http.Request) (*http.Response, error) { return nil, errors.New("no route") }); !errors.Is(err, ErrDownload) {
		t.Errorf("no internet: %v", err)
	}
	if err := try(func(*http.Request) (*http.Response, error) { return reply(503, "", ""), nil }); !errors.Is(err, ErrDownload) {
		t.Errorf("server error: %v", err)
	}
	if err := try(func(*http.Request) (*http.Response, error) { return reply(200, "<html>sign in</html>", ""), nil }); err == nil {
		t.Error("a web page was taken for the catalog")
	}
	var asked []string
	if err := try(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Host)
		return reply(302, "", "https://example.com/x"), nil
	}); !errors.Is(err, ErrDownload) || len(asked) != 1 {
		t.Errorf("sent to another host: %v, asked %v", err, asked)
	}
	if c.Version() != 0 {
		t.Fatalf("version %d after failures", c.Version())
	}
	ok := func(*http.Request) (*http.Response, error) { return reply(200, good, ""), nil }
	if err := try(ok); err != nil || c.HMSText("0300_1800_0001_0005") != "Homing failed." {
		t.Errorf("good file: %v, text %q", err, c.HMSText("0300_1800_0001_0005"))
	}
	if err := try(ok); !errors.Is(err, ErrNotNewer) {
		t.Errorf("the same file again: %v", err)
	}
}
