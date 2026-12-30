package printer

import (
	"log/slog"
	"regexp"
	"sync"
	"time"
)

// remindEvery is how often a printer that stays away is mentioned again.
const remindEvery = 24 * time.Hour

// Outage keeps the log short while a printer is away: a driver tries again
// every minute, for days when the printer is switched off. Logged are the
// first failure, each new reason, a reminder once a day and the return.
type Outage struct {
	log      *slog.Logger
	mu       sync.Mutex
	now      func() time.Time
	since    time.Time // zero while the printer answers
	logged   time.Time
	attempts int
	reasons  map[string]bool
}

// NewOutage logs to log.
func NewOutage(log *slog.Logger) *Outage { return &Outage{log: log, now: time.Now} }

// addresses are left out when reasons are compared: the local port differs
// in every attempt.
var addresses = regexp.MustCompile(`\d+\.\d+\.\d+\.\d+(:\d+)?`)

// Failed notes a session that ended or could not begin, and returns how many
// did since the printer last answered.
func (o *Outage) Failed(host string, err error) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	if o.since.IsZero() {
		o.since, o.attempts, o.reasons = now, 0, map[string]bool{}
	}
	o.attempts++
	reason := ""
	if err != nil {
		reason = addresses.ReplaceAllString(err.Error(), "")
	}
	if o.reasons[reason] && now.Sub(o.logged) < remindEvery {
		return o.attempts
	}
	o.reasons[reason], o.logged = true, now
	o.log.Warn("printer not reachable", "host", host, "err", err, "attempts", o.attempts,
		"since", o.since.Format(time.RFC3339))
	return o.attempts
}

// Back notes that the printer answers again.
func (o *Outage) Back() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.since.IsZero() {
		return
	}
	o.log.Info("printer reachable again", "away", o.now().Sub(o.since).Round(time.Second).String(), "attempts", o.attempts)
	o.since = time.Time{}
}
