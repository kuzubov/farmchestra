package plates

import (
	"context"
	"errors"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// ErrOnBed: the printer sees something on its bed.
var ErrOnBed = errors.New("the printer still sees something on its bed")

// ErrLooking: the bed of the printer is being looked at for another caller.
var ErrLooking = errors.New("the printer is looking at its bed right now")

// BedFree has the printer look whether something is still on its bed: nil =
// nothing seen, or the printer cannot look now (it has no such check, is off
// or prints already); ErrOnBed = something is there; any other error = the
// check did not work and nothing is known.
func (m *Manager) BedFree(ctx context.Context, id string) error {
	st, ok := m.hub.Get(id)
	if !ok || !st.Online || !st.SeesBed || st.Busy() || m.drivers == nil {
		return nil
	}
	m.mu.Lock()
	if m.looking[id] || m.reading[id] != nil {
		m.mu.Unlock()
		return ErrLooking
	}
	m.looking[id] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.looking, id)
		m.mu.Unlock()
	}()
	return m.look(ctx, id, st)
}

// emptyFor is how long a bed seen empty counts as empty: a print started
// right after "Bed is clear" does not have the printer look twice.
const emptyFor = 10 * time.Minute

// Vouch: a person looked and says that the bed is clear, whatever the printer
// sees. It holds until the next print.
func (m *Manager) Vouch(id string) {
	m.mu.Lock()
	m.vouched[id] = true
	m.mu.Unlock()
}

// knownEmpty tells whether the bed was seen empty a moment ago or a person
// vouched for it.
func (m *Manager) knownEmpty(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.emptyAt[id]
	return m.vouched[id] || (ok && time.Since(at) < emptyFor)
}

// printing forgets what is known of the bed once something is printed on it.
func (m *Manager) printing(st printer.Status) {
	if !st.Busy() {
		return
	}
	m.mu.Lock()
	delete(m.vouched, st.ID)
	delete(m.emptyAt, st.ID)
	m.mu.Unlock()
}

// look is BedFree for a caller that keeps others from moving the printer.
func (m *Manager) look(ctx context.Context, id string, st printer.Status) error {
	d, _ := m.drivers.Driver(id)
	c, ok := d.(printer.BedChecker)
	if !ok {
		return nil
	}
	m.mu.Lock()
	delete(m.emptyAt, id)
	m.mu.Unlock()
	// The printer switches its light on for the pictures and leaves it on.
	if m.lights != nil && m.lights.LightState(id) == "off" {
		defer func() {
			c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := m.lights.SetLight(c, id, false); err != nil {
				m.log.Warn("bed check: light back off", "printer", id, "err", err)
			}
		}()
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		found bool
		err   error
	}
	got := make(chan answer, 1)
	go func() {
		found, err := c.CheckBed(ctx, st.Plate != nil && st.Plate.Type == "textured_pei")
		got <- answer{found, err}
	}()
	seen := st.PrintError // an error from before the check says nothing about it
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case a := <-got:
			m.log.Info("bed looked at", "printer", id, "found", a.found, "err", a.err)
			if a.err == nil && a.found {
				return ErrOnBed
			}
			if a.err == nil {
				m.mu.Lock()
				m.emptyAt[id] = time.Now()
				m.mu.Unlock()
			}
			return a.err
		case <-tick.C:
			cur, _ := m.hub.Get(id)
			if err := newError(cur, &seen); err != nil {
				m.log.Warn("bed check stopped", "printer", id, "err", err)
				return err
			}
		}
	}
}

// newError is the error a printer reports now, unless it is the one seen before.
func newError(cur printer.Status, seen *string) error {
	if cur.PrintError == *seen {
		return nil
	}
	*seen = cur.PrintError
	if cur.PrintError == "" {
		return nil
	}
	if cur.PrintErrorText != "" {
		return &StoppedError{Text: cur.PrintErrorText}
	}
	return &StoppedError{Text: cur.PrintError}
}
