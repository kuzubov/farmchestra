package camera

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

type fakeLights struct {
	mu    sync.Mutex
	state string
	sets  []bool
}

func (f *fakeLights) LightState(string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeLights) SetLight(_ context.Context, _ string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets = append(f.sets, on)
	f.state = map[bool]string{true: "on", false: "off"}[on]
	return nil
}

func (f *fakeLights) calls() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.sets...)
}

func TestUseLight(t *testing.T) {
	lightLinger = 50 * time.Millisecond
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	// Off: switched on for two readers, back off once after the last one.
	f := &fakeLights{state: "off"}
	m := New(log, "", nil, f)
	r1 := m.useLight(ctx, "p")
	r2 := m.useLight(ctx, "p")
	r1()
	r1() // twice is once
	time.Sleep(100 * time.Millisecond)
	if got := f.calls(); len(got) != 1 || !got[0] {
		t.Fatalf("while a reader is left: %v", got)
	}
	r2()
	time.Sleep(150 * time.Millisecond)
	if got := f.calls(); len(got) != 2 || got[1] {
		t.Fatalf("after the last reader: %v", got)
	}

	// On already: left alone.
	f = &fakeLights{state: "on"}
	m = New(log, "", nil, f)
	m.useLight(ctx, "p")()
	time.Sleep(100 * time.Millisecond)
	if got := f.calls(); len(got) != 0 {
		t.Fatalf("light that was on: %v", got)
	}

	// Switched off by a person meanwhile: not touched again.
	f = &fakeLights{state: "off"}
	m = New(log, "", nil, f)
	r := m.useLight(ctx, "p")
	f.mu.Lock()
	f.state = "off"
	f.mu.Unlock()
	r()
	time.Sleep(100 * time.Millisecond)
	if got := f.calls(); len(got) != 1 {
		t.Fatalf("light a person switched off: %v", got)
	}

	// No light: nothing.
	f = &fakeLights{state: ""}
	m = New(log, "", nil, f)
	m.useLight(ctx, "p")()
	time.Sleep(100 * time.Millisecond)
	if got := f.calls(); len(got) != 0 {
		t.Fatalf("printer without a light: %v", got)
	}
}
