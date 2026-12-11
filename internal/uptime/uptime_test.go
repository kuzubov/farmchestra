package uptime

import (
	"strings"
	"testing"
	"time"
)

// Both the old ("farmd") and the new start line count.
func TestParseRuns(t *testing.T) {
	log := `time=2026-12-02T10:00:00.000+01:00 level=INFO msg="farmd starting" version=dev
time=2026-12-02T10:05:00.000+01:00 level=INFO msg=event
not a log line
time=2026-12-02T12:00:00.000+01:00 level=INFO msg="farmchestra starting" version=dev
time=2026-12-02T12:30:00.000+01:00 level=INFO msg="shutting down"
time=2026-12-02T14:00:00.000+01:00 level=INFO msg="farmd starting" version=dev
`
	now, _ := time.Parse(time.RFC3339, "2026-12-02T14:00:01+01:00")
	runs := parseRuns(strings.NewReader(log), now)
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2 (the current one left out)", len(runs))
	}
	if runs[0].Seen.Format("15:04") != "10:05" || runs[1].Seen.Format("15:04") != "12:30" {
		t.Errorf("run ends %v %v", runs[0].Seen, runs[1].Seen)
	}
}
