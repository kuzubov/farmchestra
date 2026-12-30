package printer

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestOutageLogsOnce(t *testing.T) {
	var buf bytes.Buffer
	now := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	o := NewOutage(slog.New(slog.NewTextHandler(&buf, nil)))
	o.now = func() time.Time { return now }
	lines := func() int { return strings.Count(buf.String(), "\n") }

	o.Back() // nothing was wrong
	if lines() != 0 {
		t.Fatalf("logged without an outage: %s", buf.String())
	}
	for i := range 60 { // an hour, another local port each time
		o.Failed("10.0.0.5", fmt.Errorf("read tcp 10.0.0.2:%d->10.0.0.5:8883: i/o timeout", 50000+i))
		now = now.Add(time.Minute)
	}
	if lines() != 1 {
		t.Fatalf("want 1 line for the same reason, got %d:\n%s", lines(), buf.String())
	}
	for range 5 { // two reasons taking turns
		o.Failed("10.0.0.5", errors.New("refused"))
		o.Failed("10.0.0.5", errors.New("i/o timeout"))
	}
	if lines() != 3 {
		t.Fatalf("want a line for each new reason, got %d:\n%s", lines(), buf.String())
	}
	now = now.Add(remindEvery)
	o.Failed("10.0.0.5", errors.New("refused"))
	o.Failed("10.0.0.5", errors.New("i/o timeout"))
	if lines() != 4 {
		t.Fatalf("want one reminder after a day, got %d:\n%s", lines(), buf.String())
	}
	o.Back()
	if !strings.Contains(buf.String(), "away=25h0m0s attempts=72") {
		t.Fatalf("the return does not sum it up:\n%s", buf.String())
	}
	o.Failed("10.0.0.5", errors.New("refused"))
	if lines() != 6 {
		t.Fatalf("a new outage is logged again, got %d:\n%s", lines(), buf.String())
	}
}
