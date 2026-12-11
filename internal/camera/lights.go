package camera

import (
	"context"
	"time"
)

// Lights reads and switches the chamber lights of the printers.
type Lights interface {
	// LightState is "on", "off", or "" when the printer has no light (or it is unknown).
	LightState(id string) string
	SetLight(ctx context.Context, id string, on bool) error
}

// lightUse counts the camera readers of one printer and remembers whether the
// farm switched its light on for them.
type lightUse struct {
	users int
	ours  bool // the light was off and the farm switched it on
	timer *time.Timer
}

// lightSettle is how long the camera gets to adjust to the light just switched on.
const lightSettle = 1500 * time.Millisecond

// lightLinger keeps the light on for a while after the last reader, so
// snapshots taken one after another do not make it blink.
var lightLinger = 15 * time.Second

// useLight switches the printer's light on for a camera reader when it is off,
// and returns the function the reader calls when done: after the last reader
// the light goes back off, unless someone switched it meanwhile.
func (m *Manager) useLight(ctx context.Context, id string) func() {
	if m.lights == nil {
		return func() {}
	}
	m.mu.Lock()
	u := m.lit[id]
	if u == nil {
		u = &lightUse{}
		m.lit[id] = u
	}
	u.users++
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	turnOn := !u.ours && m.lights.LightState(id) == "off"
	if turnOn {
		u.ours = true
	}
	m.mu.Unlock()

	if turnOn {
		if err := m.lights.SetLight(ctx, id, true); err != nil {
			m.log.Warn("camera light on", "printer", id, "err", err)
			m.mu.Lock()
			u.ours = false
			m.mu.Unlock()
		} else {
			m.log.Info("camera light on", "printer", id)
			select {
			case <-ctx.Done():
			case <-time.After(lightSettle):
			}
		}
	}

	once := false
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if once {
			return
		}
		once = true
		u.users--
		if u.users > 0 || !u.ours {
			return
		}
		u.timer = time.AfterFunc(lightLinger, func() { m.lightBack(id, u) })
	}
}

// lightBack switches off the light the farm switched on, when nobody reads
// the camera any more and the light is still on.
func (m *Manager) lightBack(id string, u *lightUse) {
	m.mu.Lock()
	if u.users > 0 || !u.ours {
		m.mu.Unlock()
		return
	}
	u.ours, u.timer = false, nil
	m.mu.Unlock()
	if m.lights.LightState(id) != "on" {
		return // someone switched it off already
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := m.lights.SetLight(ctx, id, false); err != nil {
		m.log.Warn("camera light off", "printer", id, "err", err)
		return
	}
	m.log.Info("camera light back off", "printer", id)
}
