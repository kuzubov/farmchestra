package power

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

func init() { poll = 5 * time.Millisecond }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func reset() {
	mu.Lock()
	acts = map[int64]Activity{}
	stopping = false
	mu.Unlock()
}

// The stop waits for the work under way, then backs up, then stops.
func TestStopWaitsForWork(t *testing.T) {
	reset()
	var backedUp, stopped atomic.Bool
	var got atomic.Value
	m := New(quiet(), func(context.Context) error {
		if len(Busy()) != 0 {
			t.Error("backup while work runs")
		}
		backedUp.Store(true)
		return nil
	}, func(a Action) {
		if !backedUp.Load() {
			t.Error("stopped before the backup")
		}
		got.Store(a)
		stopped.Store(true)
	})

	done := Begin("sending a print")
	if err := m.Request(StopServer, false); err != nil {
		t.Fatal(err)
	}
	if !Stopping() {
		t.Fatal("not stopping")
	}
	time.Sleep(50 * time.Millisecond)
	if stopped.Load() {
		t.Fatal("stopped while work runs")
	}
	if st := m.Status(); st.Phase != PhaseWaiting || len(st.Busy) != 1 {
		t.Fatalf("status %+v", st)
	}
	done()
	done() // twice is harmless
	waitFor(t, stopped.Load)
	if got.Load() != StopServer {
		t.Errorf("action %v", got.Load())
	}
}

func TestCancelAndForce(t *testing.T) {
	reset()
	var stopped atomic.Bool
	m := New(quiet(), nil, func(Action) { stopped.Store(true) })
	done := Begin("slicing")
	defer done()

	if err := m.Request(RestartServer, false); err != nil {
		t.Fatal(err)
	}
	if err := m.Cancel(); err != nil {
		t.Fatal(err)
	}
	if Stopping() || m.Status().Stopping {
		t.Fatal("still stopping after cancel")
	}
	time.Sleep(30 * time.Millisecond)
	if stopped.Load() {
		t.Fatal("stopped after cancel")
	}

	if err := m.Request(RestartServer, false); err != nil {
		t.Fatal(err)
	}
	if err := m.Request(RestartServer, true); err != nil { // stop now anyway
		t.Fatal(err)
	}
	waitFor(t, stopped.Load)
	if err := m.Cancel(); err == nil {
		t.Error("cancel after the stop began")
	}
}

func TestUnknownAction(t *testing.T) {
	reset()
	m := New(quiet(), nil, func(Action) {})
	if err := m.Request("format_disk", false); err == nil {
		t.Fatal("unknown action accepted")
	}
	if Stopping() {
		t.Fatal("stopping after a refused request")
	}
}
