package hms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Creality printers send an error as a key ("key839"). Creality numbers the same
// error 2839 and shows it as FR2839: 2000 + the number of the key. (Compared
// for all keys in the published K2 firmware that have a text, 55 of 201: the
// other keys are messages of Klipper, which the printer sends in words.)
//
// The texts are a table in the pages of Creality Print, which Creality
// publishes on GitHub (AGPL-3.0). As with Bambu's catalog they are not part of
// Farmchestra: a person has them downloaded, or imports the file.
const (
	// CrealityPage is where a person finds the file: the big .js there.
	CrealityPage = "https://github.com/CrealityOfficial/CrealityPrint/tree/master/resources/web/deviceMgr/assets"
	crealityList = "https://api.github.com/repos/CrealityOfficial/CrealityPrint/contents/resources/web/deviceMgr/assets"
	crealityFile = "creality_en.json"
	crealityWiki = "https://wiki.creality.com/en/printers-general-documents/"
)

// crealityTexts is what is kept in the data directory.
type crealityTexts struct {
	SHA    string                  `json:"sha,omitempty"` // of the file it was read from, "" for an imported one
	Date   string                  `json:"date"`          // day it was installed
	Errors map[string]crealityText `json:"errors"`        // by number, "2839"
}

type crealityText struct {
	Code string `json:"code,omitempty"` // as the printer shows it: "FR2839"
	Text string `json:"text"`
}

// CrealityInfo describes the Creality texts in use.
type CrealityInfo struct {
	Date        string `json:"date"` // "" when there are none
	Codes       int    `json:"codes"`
	DownloadURL string `json:"download_url"`
}

func (c *Catalog) CrealityInfo() CrealityInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return CrealityInfo{Date: c.creality.Date, Codes: len(c.creality.Errors), DownloadURL: CrealityPage}
}

func (c *Catalog) loadCreality() {
	b, err := os.ReadFile(filepath.Join(c.dir, crealityFile))
	if err != nil {
		return
	}
	var t crealityTexts
	if err := json.Unmarshal(b, &t); err != nil {
		c.log.Warn("creality error texts", "err", err)
		return
	}
	c.mu.Lock()
	c.creality = t
	c.mu.Unlock()
}

// DownloadCreality gets the texts from Creality's repository on GitHub and
// installs them. Like Download it runs only when a person presses the button.
func (c *Catalog) DownloadCreality(ctx context.Context) error {
	return c.downloadCreality(ctx, http.DefaultTransport)
}

func (c *Catalog) downloadCreality(ctx context.Context, rt http.RoundTripper) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	b, err := c.fetch(ctx, rt, crealityList, githubHost)
	if err != nil {
		return err
	}
	var files []struct {
		Name string `json:"name"`
		SHA  string `json:"sha"`
		Size int    `json:"size"`
		URL  string `json:"download_url"`
	}
	if err := json.Unmarshal(b, &files); err != nil {
		return fmt.Errorf("%w: the list of files: %v", ErrDownload, err)
	}
	// The name changes with every version; the table is in the big script.
	sort.SliceStable(files, func(i, j int) bool { return files[i].Size > files[j].Size })
	c.mu.RLock()
	have := c.creality.SHA
	c.mu.RUnlock()
	tried := 0
	for _, f := range files {
		if !strings.HasSuffix(f.Name, ".js") || tried == 3 {
			continue
		}
		if f.SHA != "" && f.SHA == have {
			return ErrNotNewer
		}
		tried++
		b, err := c.fetch(ctx, rt, f.URL, githubHost)
		if err != nil {
			return err
		}
		if t, err := parseCreality(b); err == nil {
			return c.installCreality(t, f.SHA)
		}
	}
	return errors.New("Creality's files have changed: no table of error codes found in them")
}

func (c *Catalog) installCreality(errs map[string]crealityText, sha string) error {
	t := crealityTexts{SHA: sha, Date: time.Now().Format("2006-01-02"), Errors: errs}
	b, err := json.MarshalIndent(t, "", " ")
	if err != nil {
		return err
	}
	if err := c.write(crealityFile, b); err != nil {
		return err
	}
	c.mu.Lock()
	c.creality = t
	c.mu.Unlock()
	c.log.Info("creality error texts installed", "codes", len(errs))
	return nil
}

var (
	crealityNames = regexp.MustCompile(`\d+:\{code:"([A-Z]{2}(\d{4}))"`)
	crealityKey   = regexp.MustCompile(`\bkey(\d{1,4})\b`)
	crealityPlain = regexp.MustCompile(`^key\d{1,4}$`)
	crealityHead  = regexp.MustCompile(`^[A-Z]{2}\d{4}\s*:\s*`)
)

// parseCreality reads the table printerCode={2839:"filament runs out",...} and
// the names of the codes out of the script.
func parseCreality(b []byte) (map[string]crealityText, error) {
	s := string(b)
	const start = "printerCode={"
	i := strings.Index(s, start)
	if i < 0 {
		return nil, errors.New("no table of Creality error codes in the file")
	}
	names := map[string]string{}
	for _, m := range crealityNames.FindAllStringSubmatch(s, -1) {
		names[m[2]] = m[1]
	}
	out := map[string]crealityText{}
	for p := i + len(start); p < len(s) && s[p] != '}'; {
		n := p
		for n < len(s) && s[n] != ':' && n-p < 12 {
			n++
		}
		if n+1 >= len(s) || s[n] != ':' {
			return nil, errors.New("the table of Creality error codes cannot be read")
		}
		num := strings.TrimLeft(s[p:n], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") // TE3213
		if f, err := strconv.ParseFloat(num, 64); err == nil {        // 30000 is written 3e4
			num = strconv.Itoa(int(f))
		}
		text, end, ok := jsString(s, n+1)
		if !ok {
			return nil, errors.New("the table of Creality error codes cannot be read")
		}
		if text = crealityClean(text); text != "" && !strings.HasPrefix(strings.ToLower(text), "unknown") {
			out[num] = crealityText{Code: names[num], Text: text}
		}
		if p = end; p < len(s) && s[p] == ',' {
			p++
		}
	}
	if len(out) < 20 {
		return nil, errors.New("the table of Creality error codes is empty")
	}
	return out, nil
}

// jsString reads the quoted text at s[p:] and returns where it ends.
func jsString(s string, p int) (text string, end int, ok bool) {
	q := s[p]
	if q != '"' && q != '\'' && q != '`' {
		return "", p, false
	}
	var b strings.Builder
	for p++; p < len(s); p++ {
		switch {
		case s[p] == q:
			return b.String(), p + 1, true
		case s[p] != '\\':
			b.WriteByte(s[p])
		case p+1 < len(s):
			p++
			switch s[p] {
			case 'n', 'r', 't':
				b.WriteByte(' ')
			case 'u':
				if p+4 < len(s) {
					if r, err := strconv.ParseUint(s[p+1:p+5], 16, 32); err == nil {
						b.WriteRune(rune(r))
						p += 4
					}
				}
			default:
				b.WriteByte(s[p])
			}
		}
	}
	return "", p, false
}

func crealityClean(t string) string {
	t = html.UnescapeString(t)
	t = strings.NewReplacer("\uff1a", ": ", "\uff0c", ", ", "\u3002", ". ").Replace(t)
	t = strings.Join(strings.Fields(t), " ")
	t = crealityHead.ReplaceAllString(t, "")
	if r, n := utf8.DecodeRuneInString(t); n > 0 {
		t = string(unicode.ToUpper(r)) + t[n:]
	}
	return t
}

// crealityOf finds the text for a key of the printer. Caller holds c.mu.
func (c *Catalog) crealityOf(key string) (crealityText, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(key, "key"))
	if err != nil {
		return crealityText{}, false
	}
	if n < 1000 {
		n += 2000
	}
	t, ok := c.creality.Errors[strconv.Itoa(n)]
	return t, ok
}

func (t crealityText) String() string {
	if t.Code == "" {
		return t.Text
	}
	return t.Code + ": " + t.Text
}

// CrealityText describes an error of a Creality printer: a key ("key839") or a
// message with one in it ({"code":"key839",...}). url is Creality's page about
// it. Both are "" when unknown.
func (c *Catalog) CrealityText(code string) (text, url string) {
	key := code
	if !crealityPlain.MatchString(code) {
		m := crealityKey.FindString(code)
		if m == "" || !strings.Contains(code, `"code"`) {
			return "", ""
		}
		key = m
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	t, ok := c.crealityOf(key)
	if !ok {
		return "", ""
	}
	if t.Code != "" {
		url = crealityWiki + t.Code
	}
	return t.String(), url
}

// fetch gets one file. Redirects stay on the hosts that ok allows.
func (c *Catalog) fetch(ctx context.Context, rt http.RoundTripper, from string, ok func(host string) bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDownload, err)
	}
	if req.URL.Scheme != "https" || !ok(strings.ToLower(req.URL.Hostname())) {
		return nil, fmt.Errorf("%w: not an address to download from: %s", ErrDownload, req.URL.Host)
	}
	client := &http.Client{Transport: rt, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || r.URL.Scheme != "https" || !ok(strings.ToLower(r.URL.Hostname())) {
			return fmt.Errorf("sent on to another address: %s", r.URL.Host)
		}
		return nil
	}}
	req.Header.Set("User-Agent", "Farmchestra")
	c.log.Info("error codes: download asked for by a person", "from", from)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDownload, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: the server answered %s", ErrDownload, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalog+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDownload, err)
	}
	if len(b) > maxCatalog {
		return nil, fmt.Errorf("%w: the file is too big", ErrDownload)
	}
	return b, nil
}

func githubHost(h string) bool {
	return h == "api.github.com" || h == "raw.githubusercontent.com"
}
