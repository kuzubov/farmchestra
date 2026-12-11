// Package storage scans and cleans the printers' own storage (SD card, USB drive,
// internal memory) through the drivers that support it.
package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

const (
	firstScanDelay = 20 * time.Second
	rescanEvery    = 6 * time.Hour
	checkEvery     = 10 * time.Minute
	scanTimeout    = 3 * time.Minute
)

// ErrNotSupported: the printer driver has no storage access.
var ErrNotSupported = errors.New("storage access is not supported for this printer")

// ErrBusy: a scan or delete is already running for this printer.
var ErrBusy = errors.New("storage operation already running, try again shortly")

// StatusSource gives the live printer status (the hub).
type StatusSource interface {
	Get(id string) (printer.Status, bool)
	SetStorage(id string, u *printer.StorageUsage)
	SetStorageTask(id string, t *printer.StorageTask)
	SetTransferRate(id string, bps int64)
}

// Manager keeps the latest scan per printer and publishes it through the hub.
type Manager struct {
	log    *slog.Logger
	status StatusSource
	stores map[string]printer.Storage

	mu    sync.Mutex
	last  map[string]printer.StorageUsage
	locks map[string]chan struct{} // one storage operation at a time per printer
	tasks map[string]bool          // background archive running

	// OnRate is called with a new measured download speed (bytes/s) of a printer.
	OnRate func(id string, bps int64)
}

// New creates a manager; printers are attached with Add.
func New(log *slog.Logger, status StatusSource) *Manager {
	return &Manager{log: log, status: status, stores: map[string]printer.Storage{},
		last: map[string]printer.StorageUsage{}, locks: map[string]chan struct{}{}, tasks: map[string]bool{}}
}

// Add attaches a printer driver; drivers without storage access are ignored.
func (m *Manager) Add(d printer.Driver) {
	if s, ok := d.(printer.Storage); ok {
		m.mu.Lock()
		m.stores[d.ID()] = s
		m.mu.Unlock()
	}
}

// Remove detaches a printer.
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	delete(m.stores, id)
	delete(m.last, id)
	m.mu.Unlock()
}

func (m *Manager) ids() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.stores))
	for id := range m.stores {
		out = append(out, id)
	}
	return out
}

// Run scans every printer shortly after start, then rescans stale results
// while printers are not printing (a scan walks the whole storage).
func (m *Manager) Run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(firstScanDelay):
	}
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		for _, id := range m.ids() {
			if m.due(id) {
				if _, err := m.scan(ctx, id, false); err != nil && !errors.Is(err, printer.ErrOffline) && !errors.Is(err, ErrBusy) {
					m.log.Warn("storage scan failed", "printer", id, "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) due(id string) bool {
	st, ok := m.status.Get(id)
	if !ok || !st.Online || st.State == printer.StatePrinting || st.State == printer.StatePreparing {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.last[id]
	return !ok || u.ScannedAt.IsZero() || time.Since(u.ScannedAt) > rescanEvery
}

// lock waits for the printer's storage to be free; with wait=false it fails at once
// (background scans skip busy printers, user requests wait their turn).
func (m *Manager) lock(ctx context.Context, id string, wait bool) error {
	m.mu.Lock()
	ch := m.locks[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		m.locks[id] = ch
	}
	m.mu.Unlock()
	if !wait {
		select {
		case ch <- struct{}{}:
			return nil
		default:
			return ErrBusy
		}
	}
	select {
	case ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ErrBusy
	}
}

func (m *Manager) unlock(id string) {
	m.mu.Lock()
	ch := m.locks[id]
	m.mu.Unlock()
	<-ch
}

func (m *Manager) store(id string) (printer.Storage, error) {
	m.mu.Lock()
	s, ok := m.stores[id]
	m.mu.Unlock()
	if !ok {
		return nil, ErrNotSupported
	}
	if st, ok := m.status.Get(id); !ok || !st.Online {
		return nil, printer.ErrOffline
	}
	return s, nil
}

// Scan walks the storage of one printer and publishes the result.
func (m *Manager) Scan(ctx context.Context, id string) (printer.StorageUsage, error) {
	return m.scan(ctx, id, true)
}

func (m *Manager) scan(ctx context.Context, id string, wait bool) (printer.StorageUsage, error) {
	s, err := m.store(id)
	if err != nil {
		return printer.StorageUsage{}, err
	}
	if err := m.lock(ctx, id, wait); err != nil {
		return printer.StorageUsage{}, err
	}
	defer m.unlock(id)

	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	start := time.Now()
	u, err := s.ScanStorage(ctx)
	m.mu.Lock()
	if err != nil {
		// keep the last good numbers, remember the error
		u = m.last[id]
		u.Error = err.Error()
	}
	m.last[id] = u
	m.mu.Unlock()
	m.status.SetStorage(id, &u)
	if err == nil {
		m.log.Info("storage scanned", "printer", id, "files", u.Files, "used_mb", u.Used>>20, "took", time.Since(start).Round(time.Millisecond))
	}
	return u, err
}

// List lists one folder of a printer's storage.
func (m *Manager) List(ctx context.Context, id, dir string) ([]printer.FileEntry, error) {
	s, err := m.store(id)
	if err != nil {
		return nil, err
	}
	if err := m.lock(ctx, id, true); err != nil {
		return nil, err
	}
	defer m.unlock(id)
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	return s.ListFiles(ctx, dir)
}

// RejectedFile is a file the farm refused to delete.
type RejectedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Delete removes files after safety checks, then rescans in the background.
func (m *Manager) Delete(ctx context.Context, id string, paths []string) (deleted int, rejected []RejectedFile, err error) {
	s, err := m.store(id)
	if err != nil {
		return 0, nil, err
	}
	st, _ := m.status.Get(id)
	busyPrinting := st.State == printer.StatePrinting || st.State == printer.StatePaused || st.State == printer.StatePreparing

	var ok []string
	for _, p := range paths {
		p = path.Clean("/" + p)
		cat, protected := printer.Classify(p, false)
		switch {
		case p == "/":
			rejected = append(rejected, RejectedFile{p, "not a file"})
		case protected:
			rejected = append(rejected, RejectedFile{p, "belongs to the printer firmware"})
		case busyPrinting && cat == printer.CatPrints:
			rejected = append(rejected, RejectedFile{p, "print files cannot be deleted while the printer is printing"})
		default:
			ok = append(ok, p)
		}
	}
	if len(ok) == 0 {
		return 0, rejected, nil
	}

	if err := m.lock(ctx, id, true); err != nil {
		return 0, rejected, err
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	n, derr := s.DeleteFiles(ctx, ok)
	cancel()
	m.unlock(id)
	m.log.Info("storage files deleted", "printer", id, "deleted", n, "requested", len(ok), "err", derr)
	if derr != nil {
		rejected = append(rejected, RejectedFile{"", fmt.Sprint(derr)})
	}

	go func() {
		if _, err := m.Scan(context.Background(), id); err != nil {
			m.log.Warn("storage rescan after delete failed", "printer", id, "err", err)
		}
	}()
	return n, rejected, nil
}
