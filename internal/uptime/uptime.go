// Package uptime records when the farm server runs. Reports need it: while the
// server is down nothing is known about the printers, which is not the same as
// "the printer was off".
package uptime

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// tick is how often the current run's "alive" mark moves.
const tick = time.Minute

// Run records the current run until ctx ends. The first time (no runs stored
// yet) the past runs are read from the server log files, oldest first.
func Run(ctx context.Context, log *slog.Logger, st *store.Store, logFiles []string) {
	start := time.Now()
	if n, err := st.CountServerRuns(ctx); err == nil && n == 0 {
		var past []store.ServerRun
		for _, f := range logFiles {
			past = append(past, RunsFromLog(f, start)...)
		}
		// A quiet log ends a run too early: the server was alive at least
		// until the last printer event it stored before the next start.
		for i := range past {
			next := start
			if i+1 < len(past) {
				next = past[i+1].Start
			}
			if t, err := st.LastActivity(ctx, past[i].Start, next); err == nil && t.After(past[i].Seen) {
				past[i].Seen = t
			}
		}
		if len(past) > 0 {
			if err := st.AddServerRuns(ctx, past); err != nil {
				log.Warn("server runs from log", "err", err)
			} else {
				log.Info("server runs read from the log", "runs", len(past))
			}
		}
	}
	id, err := st.StartServerRun(ctx, start)
	if err != nil {
		log.Warn("server run not recorded", "err", err)
		return
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = st.TouchServerRun(context.Background(), id, time.Now())
			return
		case now := <-t.C:
			if err := st.TouchServerRun(ctx, id, now); err != nil {
				log.Warn("server run mark", "err", err)
			}
		}
	}
}

// RunsFromLog reads past runs from a server log: each run starts at a
// "farmchestra starting" line (or "farmd starting", the name before the
// rename) and ends at the last line before the next start.
// Runs that start at or after before (the current one) are left out.
func RunsFromLog(path string, before time.Time) []store.ServerRun {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseRuns(f, before)
}

func parseRuns(r io.Reader, before time.Time) []store.ServerRun {
	var out []store.ServerRun
	var cur *store.ServerRun
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "time=") {
			continue
		}
		stamp, _, _ := strings.Cut(line[5:], " ")
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			continue
		}
		if !t.Before(before.Add(-5 * time.Second)) {
			break
		}
		if strings.Contains(line, `msg="farmchestra starting"`) || strings.Contains(line, `msg="farmd starting"`) {
			if cur != nil {
				out = append(out, *cur)
			}
			cur = &store.ServerRun{Start: t, Seen: t}
			continue
		}
		if cur != nil && t.After(cur.Seen) {
			cur.Seen = t
		}
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}
