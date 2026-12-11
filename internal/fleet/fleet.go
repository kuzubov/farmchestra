// Package fleet keeps the list of farm printers: it starts and stops their
// drivers at runtime, adds printers found on the network and removes them.
package fleet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/printer/bambu"
	"github.com/kuzubov/farmchestra/internal/recording"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Factory creates the driver for a printer.
type Factory func(printer.Config) (printer.Driver, error)

// How long a newly added printer has to come online before it shows itself.
const identifyWait = 90 * time.Second

// ErrNotFound: no such printer in the farm.
var ErrNotFound = errors.New("printer not found")

// Fleet is safe for concurrent use.
type Fleet struct {
	ctx      context.Context // lifetime of the drivers
	log      *slog.Logger
	hub      *hub.Hub
	store    *store.Store
	storage  *storage.Manager
	rec      *recording.Manager
	registry *bambu.Registry
	make     Factory

	addMu   sync.Mutex // one Add at a time: duplicate checks and label numbering
	mu      sync.Mutex
	running map[string]*entry
	wg      sync.WaitGroup
}

type entry struct {
	cfg    printer.Config
	d      printer.Driver
	cancel context.CancelFunc
	done   chan struct{}
}

// New creates an empty fleet; drivers run until ctx is cancelled.
func New(ctx context.Context, log *slog.Logger, h *hub.Hub, st *store.Store, sm *storage.Manager,
	rec *recording.Manager, registry *bambu.Registry, factory Factory) *Fleet {
	return &Fleet{ctx: ctx, log: log, hub: h, store: st, storage: sm, rec: rec, registry: registry,
		make: factory, running: map[string]*entry{}}
}

// Start runs the driver of a printer that is already stored.
func (f *Fleet) Start(cfg printer.Config) error {
	d, err := f.make(cfg)
	if err != nil {
		return err
	}
	f.mu.Lock()
	if _, ok := f.running[cfg.ID]; ok {
		f.mu.Unlock()
		return fmt.Errorf("printer %s is already running", cfg.ID)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	e := &entry{cfg: cfg, d: d, cancel: cancel, done: make(chan struct{})}
	f.running[cfg.ID] = e
	f.mu.Unlock()

	f.hub.Register(cfg)
	f.storage.Add(d)
	f.rec.Add(ctx, d)
	f.log.Info("printer", "label", cfg.Label, "id", cfg.ID, "brand", cfg.Brand, "host", cfg.Host)

	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		defer close(e.done)
		if err := d.Run(ctx, f.hub); err != nil {
			f.log.Error("driver stopped", "printer", cfg.ID, "err", err)
		}
	}()
	return nil
}

// Add stores a new printer, starts it and, once it is online, makes it show
// itself (blink / move the bed) so the person adding it sees which one it is.
func (f *Fleet) Add(ctx context.Context, cfg printer.Config) (printer.Config, error) {
	f.addMu.Lock()
	defer f.addMu.Unlock()
	if err := f.checkDuplicate(cfg); err != nil {
		return cfg, err
	}
	if err := f.store.AddPrinter(ctx, &cfg); err != nil {
		return cfg, err
	}
	if err := f.Start(cfg); err != nil {
		return cfg, err
	}
	f.hub.Emit(printer.Event{PrinterID: cfg.ID, Time: time.Now(), Kind: "printer_added",
		Message: "printer added to the farm"})
	go f.identifyWhenOnline(cfg.ID)
	return cfg, nil
}

func (f *Fleet) checkDuplicate(cfg printer.Config) error {
	for _, s := range f.hub.Snapshot() {
		if cfg.Host != "" && s.Host == cfg.Host {
			return fmt.Errorf("printer %s already uses address %s", s.Label, cfg.Host)
		}
		if cfg.Serial != "" && s.Serial == cfg.Serial {
			return fmt.Errorf("this printer is already in the farm as printer %s", s.Label)
		}
	}
	return nil
}

func (f *Fleet) identifyWhenOnline(id string) {
	deadline := time.Now().Add(identifyWait)
	for time.Now().Before(deadline) {
		if st, ok := f.hub.Get(id); !ok {
			return // removed meanwhile
		} else if st.Online && st.State != printer.StateUnknown {
			break
		}
		select {
		case <-f.ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
	how, err := f.Identify(f.ctx, id)
	ev := printer.Event{PrinterID: id, Time: time.Now(), Kind: "identify"}
	switch {
	case err != nil:
		ev.Message = "could not show itself: " + err.Error()
	case how == "light":
		ev.Message = "connected: blinked its light"
	case how == "bed":
		ev.Message = "connected: moved its bed"
	default:
		ev.Message = "connected"
	}
	f.hub.Emit(ev)
}

// Identify makes a printer show itself; it returns how ("light", "bed").
func (f *Fleet) Identify(ctx context.Context, id string) (string, error) {
	d, ok := f.Driver(id)
	if !ok {
		return "", ErrNotFound
	}
	idf, ok := d.(printer.Identifier)
	if !ok {
		return "", printer.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return idf.Identify(ctx)
}

// Remove stops a printer and deletes it from the farm.
func (f *Fleet) Remove(ctx context.Context, id string) error {
	f.mu.Lock()
	e, ok := f.running[id]
	delete(f.running, id)
	f.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	e.cancel()
	select {
	case <-e.done:
	case <-time.After(15 * time.Second):
		f.log.Warn("driver did not stop in time", "printer", id)
	}
	f.storage.Remove(id)
	f.rec.Remove(id)
	f.hub.Unregister(id)
	if err := f.store.DeletePrinter(ctx, id); err != nil {
		return err
	}
	f.log.Info("printer removed", "id", id, "label", e.cfg.Label, "host", e.cfg.Host)
	return nil
}

// Driver returns the running driver of a printer.
func (f *Fleet) Driver(id string) (printer.Driver, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.running[id]
	if !ok {
		return nil, false
	}
	return e.d, true
}

// Drivers returns all running drivers, sorted by id.
func (f *Fleet) Drivers() []printer.Driver {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]printer.Driver, 0, len(f.running))
	for _, e := range f.running {
		out = append(out, e.d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Wait blocks until every driver stopped (after the fleet context is cancelled).
func (f *Fleet) Wait() { f.wg.Wait() }

// Config returns the connection details of a running printer, with the address
// the driver uses now (it follows the printer when its address changes).
func (f *Fleet) Config(id string) (printer.Config, bool) {
	f.mu.Lock()
	e, ok := f.running[id]
	f.mu.Unlock()
	if !ok {
		return printer.Config{}, false
	}
	cfg := e.cfg
	if st, ok := f.hub.Get(id); ok && st.Host != "" {
		cfg.Host = st.Host
	}
	return cfg, true
}

// LightState is the chamber light of a printer now: "on", "off", or "" when it
// has none, it is unknown or the printer is offline.
func (f *Fleet) LightState(id string) string {
	st, ok := f.hub.Get(id)
	if !ok || !st.Online {
		return ""
	}
	return st.Light
}

// SetLight switches the chamber light of a printer. A command the printer did
// not confirm counts as done: its next report shows the light anyway.
func (f *Fleet) SetLight(ctx context.Context, id string, on bool) error {
	d, ok := f.Driver(id)
	if !ok {
		return fmt.Errorf("printer %s not found", id)
	}
	c, ok := d.(printer.Commander)
	if !ok {
		return printer.ErrUnsupported
	}
	a := printer.ActionLightOff
	if on {
		a = printer.ActionLightOn
	}
	if err := c.Command(ctx, a); err != nil && !errors.Is(err, printer.ErrNoAck) {
		return err
	}
	return nil
}
