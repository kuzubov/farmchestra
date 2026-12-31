package hms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func crealityScript() string {
	var b strings.Builder
	b.WriteString(`const a={2839:{code:"FR2839",level:1},2852:{code:"TR2852",level:1}},printerCode={0:"An error",2839:"filament runs out, please refill.",` +
		"2852:\"TR2852\uff1afilament detector, click &quot;Retry&quot;\",2864:\"Unknown error\",2900:'it\\'s \"open\"',3e4:\"far away\",TE3213:\"docking failed\",2901:`x\\u00b0`")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, `,%d:"text %d"`, 3000+i, i)
	}
	return b.String() + `},next={}`
}

func TestCreality(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := Load(log, dir)
	if s, u := c.CrealityText("key839"); s != "" || u != "" {
		t.Errorf("text without a catalog: %q %q", s, u)
	}
	var asked []string
	web := answer(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Host)
		if r.URL.Host == "api.github.com" {
			return reply(200, `[{"name":"p.png","size":99,"download_url":"https://raw.githubusercontent.com/p.png"},
				{"name":"small.js","sha":"s","size":1,"download_url":"https://raw.githubusercontent.com/s"},
				{"name":"Big.js","sha":"b","size":50,"download_url":"https://raw.githubusercontent.com/b"}]`, ""), nil
		}
		return reply(200, crealityScript(), ""), nil
	})
	if err := c.downloadCreality(context.Background(), web); err != nil || len(asked) != 2 {
		t.Fatalf("download: %v, asked %v", err, asked)
	}
	if err := c.downloadCreality(context.Background(), web); !errors.Is(err, ErrNotNewer) || len(asked) != 3 {
		t.Errorf("the same again: %v, asked %v", err, asked)
	}
	for _, c := range []*Catalog{c, Load(log, dir)} { // kept on disk
		for in, want := range map[string]string{
			"key839":  "FR2839: Filament runs out, please refill.",
			"key2839": "FR2839: Filament runs out, please refill.",
			`{"code":"key852", "msg":"x", "values": []}`: `TR2852: Filament detector, click "Retry"`,
			"key900":              `It's "open"`,
			"key864":              "", // no text at Creality either
			"key3213":             "Docking failed",
			"key12":               "",
			"0300_1800_0001_0005": "",
			"monkey839":           "",
		} {
			if got, _ := c.CrealityText(in); got != want {
				t.Errorf("%s: %q, want %q", in, got, want)
			}
		}
		if _, u := c.CrealityText("key839"); u != crealityWiki+"FR2839" {
			t.Errorf("page %q", u)
		}
	}
	other := answer(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.github.com" {
			t.Errorf("asked %s", r.URL)
		}
		return reply(200, `[{"name":"x.js","sha":"n","size":1,"download_url":"https://example.com/x.js"}]`, ""), nil
	})
	if err := c.downloadCreality(context.Background(), other); !errors.Is(err, ErrDownload) {
		t.Errorf("a file on another host: %v", err)
	}

	if c.creality.Errors["30000"].Text != "Far away" {
		t.Error("3e4 is not read as 30000")
	}

	d := Load(log, t.TempDir())
	if err := d.Import([]byte(crealityScript())); err != nil || d.CrealityInfo().Codes != 27 || d.Version() != 0 {
		t.Errorf("import: %v, %+v", err, d.CrealityInfo())
	}
	if err := d.Import([]byte("something else")); err == nil {
		t.Error("any file was taken")
	}
}
