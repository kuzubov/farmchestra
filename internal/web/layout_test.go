package web

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLayout(t *testing.T) {
	srv, _ := setup(t)
	do := func(method, page, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/api/layouts/"+page, strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, strings.TrimSpace(string(b))
	}
	if c, b := do("GET", "printer", ""); c != 200 || b != "[]" {
		t.Fatalf("new farm: %d %s", c, b)
	}
	want := `[{"id":"jobs","width":3},{"id":"job","width":1,"closed":true}]`
	if c, b := do("PUT", "printer", want); c != 200 {
		t.Fatalf("save: %d %s", c, b)
	}
	if _, b := do("GET", "printer", ""); b != want {
		t.Fatalf("got %s", b)
	}
	for _, bad := range []string{`{}`, `[{"id":"job","width":4}]`, `[{"id":"job","width":1},{"id":"job","width":1}]`, `[{"id":"<b>","width":1}]`} {
		if c, _ := do("PUT", "printer", bad); c != 400 {
			t.Errorf("%s: %d", bad, c)
		}
	}
	if c, _ := do("GET", "other", ""); c != 404 {
		t.Errorf("unknown page: %d", c)
	}
	if c, _ := do("PUT", "printer", `[]`); c != 200 {
		t.Errorf("reset: %d", c)
	}
	if _, b := do("GET", "printer", ""); b != "[]" {
		t.Errorf("after reset: %s", b)
	}
}
