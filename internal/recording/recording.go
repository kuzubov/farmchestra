// Package recording enforces the farm's camera recording policy on the printers.
//
// Continuous recording fills the printer storage and every video has to be moved
// to the server after the print, so it is off by default and the server turns it
// off when it finds it on. A person can enable it:
//   - once: for the current or next print only; back to off when that print ends.
//     Not stored anywhere, so a server restart also turns it off.
//   - always: stored in the database; the UI warns that it is rarely worth it.
package recording

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Modes.
const (
	Off    = "off"
	Once   = "once"
	Always = "always"
)

// ErrUnsupported: the printer has no recording control.
var ErrUnsupported = errors.New("this printer has no camera recording control")

// retryAfter limits how often a command is repeated when the printer does not follow it.
const retryAfter = time.Minute

// Manager keeps the policy per printer and applies it.
type Manager struct {
	log      *slog.Logger
	hub      *hub.Hub
	store    *store.Store
	commands map[string]printer.Commander

	mu       sync.Mutex
	mode     map[string]string
	lastSent map[string]time.Time
}

// New creates a manager; printers are attached with Add.
func New(log *slog.Logger, h *hub.Hub, st *store.Store) *Manager {
	return &Manager{log: log, hub: h, store: st, commands: map[string]printer.Commander{},
		mode: map[string]string{}, lastSent: map[string]time.Time{}}
}

// Add attaches a printer and loads its stored policy ("always" survives restarts,
// "once" does not) and measured transfer speed.
func (m *Manager) Add(ctx context.Context, d printer.Driver) {
	id := d.ID()
	settings, err := m.store.AllPrinterSettings(ctx)
	if err != nil {
		m.log.Error("load printer settings", "err", err)
	}
	mode := Off
	if settings[id].Recording == Always {
		mode = Always
	}
	m.mu.Lock()
	if c, ok := d.(printer.Commander); ok {
		m.commands[id] = c
	}
	m.mode[id] = mode
	m.mu.Unlock()
	m.hub.SetRecordingMode(id, mode)
	if bps := settings[id].TransferBps; bps > 0 {
		m.hub.SetTransferRate(id, bps)
	}
}

// Remove detaches a printer.
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	delete(m.commands, id)
	delete(m.mode, id)
	delete(m.lastSent, id)
	m.mu.Unlock()
}

// SetMode changes the policy of a printer and applies it at once.
func (m *Manager) SetMode(ctx context.Context, id, mode string) error {
	if mode != Off && mode != Once && mode != Always {
		return errors.New("mode must be off, once or always")
	}
	st, ok := m.hub.Get(id)
	if !ok {
		return errors.New("printer not found")
	}
	m.mu.Lock()
	c := m.commands[id]
	m.mu.Unlock()
	if st.Recording == "" || c == nil {
		return ErrUnsupported
	}
	stored := Off
	if mode == Always {
		stored = Always
	}
	if err := m.store.SetRecordingPolicy(ctx, id, stored); err != nil {
		return err
	}
	m.mu.Lock()
	m.mode[id] = mode
	delete(m.lastSent, id) // apply now, do not wait for the retry delay
	m.mu.Unlock()
	m.hub.SetRecordingMode(id, mode)
	m.log.Info("recording policy", "printer", id, "mode", mode)
	m.apply(ctx, st)
	return nil
}

// Run applies the policy on every status update and ends "once" after a print.
func (m *Manager) Run(ctx context.Context) {
	updates, unsubscribe := m.hub.Subscribe()
	defer unsubscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-updates:
			if !ok {
				return
			}
			switch {
			case msg.Type == "status" && msg.Printer != nil:
				m.apply(ctx, *msg.Printer)
			case msg.Type == "event" && msg.Event != nil &&
				(msg.Event.Kind == "print_finished" || msg.Event.Kind == "print_failed"):
				m.endOnce(ctx, msg.Event.PrinterID)
			}
		}
	}
}

func (m *Manager) endOnce(ctx context.Context, id string) {
	m.mu.Lock()
	if m.mode[id] != Once {
		m.mu.Unlock()
		return
	}
	m.mode[id] = Off
	delete(m.lastSent, id)
	m.mu.Unlock()
	m.hub.SetRecordingMode(id, Off)
	m.log.Info("recording for one print ended", "printer", id)
	if st, ok := m.hub.Get(id); ok {
		m.apply(ctx, st)
	}
}

// apply sends a command when the printer's recording differs from the policy.
func (m *Manager) apply(ctx context.Context, st printer.Status) {
	if !st.Online || st.Recording == "" {
		return
	}
	m.mu.Lock()
	mode := m.mode[st.ID]
	if mode == "" {
		mode = Off
	}
	want := "off"
	if mode != Off {
		want = "on"
	}
	c := m.commands[st.ID]
	if st.Recording == want || c == nil || time.Since(m.lastSent[st.ID]) < retryAfter {
		m.mu.Unlock()
		return
	}
	m.lastSent[st.ID] = time.Now()
	m.mu.Unlock()

	action := printer.ActionRecordOff
	if want == "on" {
		action = printer.ActionRecordOn
	}
	go func() {
		// not the caller's ctx: an HTTP request ends before the printer answers
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := c.Command(cctx, action)
		if err != nil && !errors.Is(err, printer.ErrNoAck) {
			m.log.Warn("recording command failed", "printer", st.ID, "action", action, "err", err)
			return
		}
		msg := "camera recording turned off (farm default)"
		if want == "on" {
			msg = "camera recording turned on (" + mode + ")"
		}
		m.hub.Emit(printer.Event{PrinterID: st.ID, Kind: "recording", Message: msg, Data: map[string]any{"mode": mode}})
	}()
}
