package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestEventsPage(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pc := printer.Config{Host: "a", Brand: "mock", Label: "1"}
	if err := st.ResolvePrinter(ctx, &pc); err != nil {
		t.Fatal(err)
	}
	add := func(kind, msg string, data map[string]any) {
		t.Helper()
		if _, err := st.InsertEvent(ctx, printer.Event{PrinterID: pc.ID, Time: time.Now(), Kind: kind, Message: msg, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		add("state", fmt.Sprint(i), nil)
	}
	add("hms_error", "ignored", map[string]any{"code": "AAAA"})
	add("hms_error", "shown", map[string]any{"code": "BBBB"})
	if err := st.SetHMSRule(ctx, HMSRule{Code: "AAAA", Level: "ignore"}); err != nil {
		t.Fatal(err)
	}
	l, n, err := st.EventsPage(ctx, pc.ID, 2, 0)
	if err != nil || n != 6 || len(l) != 2 || l[0].Message != "shown" || l[1].Message != "4" {
		t.Fatalf("first page: %v %d %v", l, n, err)
	}
	l, _, _ = st.EventsPage(ctx, pc.ID, 2, 4)
	if len(l) != 2 || l[1].Message != "0" {
		t.Fatalf("last page: %v", l)
	}
	if _, n, _ := st.EventsPage(ctx, "", 2, 0); n != 6 {
		t.Fatalf("all printers: %d", n)
	}
}
