package hms

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
)

// A made-up catalog in Bambu's format (the real one is not part of the project).
func testCatalog(ver int64) []byte {
	return []byte(fmt.Sprintf(`{"result":0,"data":{`+
		`"device_hms":{"ver":%d,"en":[{"ecode":"0500010000030004","intro":"Test HMS text"},{"ecode":"0300010000010001","intro":"Test text"}]},`+
		`"device_error":{"ver":1,"en":[{"ecode":"07038012","intro":"Test error text"}]}}}`, ver))
}

func TestNoCatalog(t *testing.T) {
	c := Load(slog.New(slog.NewTextHandler(io.Discard, nil)), t.TempDir())
	if c.Version() != 0 || c.Info().Source != "" || c.HMSText("0500_0100_0003_0004") != "" {
		t.Fatalf("empty catalog expected: %+v", c.Info())
	}
	if WikiURL("0500_0100_0003_0004") == "" {
		t.Error("a code without text still needs the wiki link")
	}
}

func TestCatalogTexts(t *testing.T) {
	c := Load(slog.New(slog.NewTextHandler(io.Discard, nil)), t.TempDir())
	if err := c.Import(testCatalog(2)); err != nil {
		t.Fatal(err)
	}
	if got := c.HMSText("0500_0100_0003_0004"); got != "Test HMS text" {
		t.Errorf("HMS text %q", got)
	}
	if got := c.ErrorText("0703_8012"); got != "Test error text" {
		t.Errorf("error text %q", got)
	}
	if c.HMSText("FFFF_FFFF_FFFF_FFFF") != "" {
		t.Error("unknown code must have no text")
	}
}

func TestDefaultLevel(t *testing.T) {
	for code, want := range map[string]Level{
		"0300_9600_0001_0002": Critical,
		"0500_0300_0002_000E": Warning, // serious: does not stop the print
		"0500_0100_0003_0004": Warning,
		"0500_0100_0004_0001": Info,
		"0500_C010":           Critical,
		"0300_400C":           Info, // a person stopped the print
		"0500_400E":           Info,
		"0700_2000_0003_0002": Info, // AMS A slot 1 ran out, switched to a linked spool
		"0703_2300_0003_0002": Info, // AMS D slot 4
		"1805_2000_0003_0002": Info, // AMS-HT F
		"0700_2000_0003_0001": Warning,
		"0700_0100_0003_0002": Warning,
	} {
		if got := DefaultLevel(code); got != want {
			t.Errorf("%s: %s, want %s", code, got, want)
		}
	}
}

func TestImport(t *testing.T) {
	dir := t.TempDir()
	c := Load(slog.New(slog.NewTextHandler(io.Discard, nil)), dir)
	if err := c.Import(testCatalog(5)); err != nil {
		t.Fatal(err)
	}
	if err := c.Import(testCatalog(c.Version())); !errors.Is(err, ErrNotNewer) {
		t.Fatalf("same version: %v", err)
	}
	if err := c.Import([]byte("<html>not a catalog</html>")); err == nil {
		t.Fatal("html accepted")
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(testCatalog(c.Version() + 1))
	zw.Close()
	if err := c.Import(gz.Bytes()); err != nil {
		t.Fatal(err)
	}
	if got := c.HMSText("0300_0100_0001_0001"); got != "Test text" || c.Info().Source != "imported" {
		t.Fatalf("after import: %q %q", got, c.Info().Source)
	}
	again := Load(slog.New(slog.NewTextHandler(io.Discard, nil)), dir)
	if again.Version() != c.Version() || again.Info().Source != "imported" {
		t.Fatalf("kept copy not loaded: %d %q", again.Version(), again.Info().Source)
	}
}
