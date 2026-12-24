// Package chips has printers read the chips (RFID tags) of the spools in their
// AMS. An AMS reads a chip only when a spool is put in while the printer is on
// and idle: a spool swapped while the printer was off, or put in during a
// print, keeps the slot's old description. The farm asks for a reading after
// the printer was switched on and after such a print, and when a person wants
// one. The AMS turns each spool for about half a minute.
package chips

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

const (
	// AutoKey is the setting that turns the readings the farm asks for by
	// itself off ("off"); anything else is on.
	AutoKey = "chip_auto_read"
	// stateKey keeps the slots still to read and when each printer was last
	// heard, over restarts of the farm.
	stateKey = "chip_state"
)

var (
	// ErrBusy: the printer prints or gets a print from the farm.
	ErrBusy = errors.New("the printer is busy: the chip can be read when it is free")
	// ErrLoaded: an AMS cannot turn a spool whose filament is in the head.
	ErrLoaded = errors.New("filament is loaded in the print head: unload it first, then the chip can be read")
	// ErrReading: another chip of this printer is being read.
	ErrReading = errors.New("the printer is reading a chip right now")
	// ErrEmpty: there is no spool in the slot.
	ErrEmpty = errors.New("the slot is empty")
	// ErrNoSlot: the printer has no such AMS slot.
	ErrNoSlot = errors.New("no such AMS slot")
	// ErrTimeout: the printer took the command but did not finish reading.
	ErrTimeout = errors.New("the printer did not finish reading the chip in time")
)

// Drivers gives the driver of a printer.
type Drivers interface {
	Driver(id string) (printer.Driver, bool)
}

// Slot is an AMS slot of a printer.
type Slot struct {
	Unit int `json:"unit"`
	Slot int `json:"slot"`
}

// Manager reads chips, one slot of a printer at a time.
type Manager struct {
	log     *slog.Logger
	hub     *hub.Hub
	store   *store.Store // may be nil (tests)
	drivers Drivers
	// Busy tells whether the farm is doing something else with a printer
	// (sending a print, checking the plate); may be nil.
	Busy func(id string) bool
	// Skip tells whether the farm must not read the chips of a printer by
	// itself: the slots are described otherwise on purpose (leftovers mode).
	Skip func(id string) bool

	mu       sync.Mutex
	online   map[string]bool
	seen     map[string]time.Time     // last report of each printer
	restored map[string]bool          // seen comes from before the farm's start
	booted   map[string]time.Time     // switched on, its slots are still to be listed
	want     map[string][]Slot        // slots to read
	reading  map[string]chan struct{} // closed when the reading ends
	quiet    map[string]time.Time     // not before: the farm was just busy with it
	saved    time.Time

	// Silence is how long a printer must have said nothing to count as
	// switched off and on. An H2D is back about 30 s after the switch, and
	// reports every second or so while it is on.
	Silence time.Duration
	// farmGap is the same over a restart of the farm, which is itself silent.
	farmGap time.Duration
	settle  time.Duration // left alone after it came on
	after   time.Duration // left alone after the farm was busy with it
	noStart time.Duration // no sign of reading for this long: nothing to wait for
	linger  time.Duration // the tag comes up to a second after the end of the reading
	timeout time.Duration // for one slot
	poll    time.Duration
}

// New creates the manager; Run must be started for the automatic readings.
func New(log *slog.Logger, h *hub.Hub, st *store.Store, d Drivers) *Manager {
	return &Manager{log: log, hub: h, store: st, drivers: d,
		online: map[string]bool{}, seen: map[string]time.Time{}, restored: map[string]bool{}, booted: map[string]time.Time{},
		want: map[string][]Slot{}, reading: map[string]chan struct{}{}, quiet: map[string]time.Time{},
		Silence: 20 * time.Second, farmGap: 3 * time.Minute, settle: 10 * time.Second, after: time.Minute,
		noStart: 12 * time.Second, linger: 3 * time.Second, timeout: 75 * time.Second, poll: 500 * time.Millisecond}
}

type state struct {
	Seen map[string]time.Time `json:"seen"`
	Want map[string][]Slot    `json:"want"`
}

// Load reads what was left to do before the farm's last stop.
func (m *Manager) Load(ctx context.Context) {
	if m.store == nil {
		return
	}
	v, err := m.store.Setting(ctx, stateKey)
	var s state
	if err != nil || v == "" || json.Unmarshal([]byte(v), &s) != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, t := range s.Seen {
		m.seen[id], m.restored[id] = t, true
	}
	for id, w := range s.Want {
		m.want[id] = w
	}
}

func (m *Manager) save(ctx context.Context) {
	if m.store == nil {
		return
	}
	m.mu.Lock()
	b, err := json.Marshal(state{Seen: m.seen, Want: m.want})
	m.saved = time.Now()
	m.mu.Unlock()
	if err == nil {
		err = m.store.SetSetting(ctx, stateKey, string(b))
	}
	if err != nil && ctx.Err() == nil {
		m.log.Warn("chips: save", "err", err)
	}
}

// Run follows the printers until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	msgs, cancel := m.hub.Subscribe()
	defer cancel()
	now := time.Now()
	for _, st := range m.hub.Snapshot() {
		m.onStatus(st, now)
	}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-msgs:
			if !ok {
				return
			}
			switch {
			case msg.Event != nil:
				if m.onEvent(*msg.Event) {
					m.save(ctx)
				}
			case msg.Printer != nil:
				m.onStatus(*msg.Printer, time.Now())
			}
		case <-t.C:
			m.tick(ctx, time.Now())
			m.mu.Lock()
			old := time.Since(m.saved) > 30*time.Second
			m.mu.Unlock()
			if old {
				m.save(ctx)
			}
		}
	}
}

// onStatus notices printers that were switched on.
func (m *Manager) onStatus(st printer.Status, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := m.online[st.ID]
	m.online[st.ID] = st.Online
	if !st.Online {
		return
	}
	last, known := m.seen[st.ID]
	gap := m.Silence
	if m.restored[st.ID] {
		gap = m.farmGap
		delete(m.restored, st.ID)
	}
	m.seen[st.ID] = now
	if !was && known && now.Sub(last) >= gap {
		m.booted[st.ID] = now
	}
}

// onEvent notes a spool put in during a print: the AMS does not read its chip
// then. It reports whether there is something new to read.
func (m *Manager) onEvent(e printer.Event) bool {
	if e.Kind != "spool_inserted" {
		return false
	}
	unit, ok1 := e.Data["unit"].(int)
	slot, ok2 := e.Data["slot"].(int)
	st, _ := e.Data["state"].(printer.State)
	if !ok1 || !ok2 || unit < 0 || free(st) {
		return false
	}
	return m.add(e.PrinterID, Slot{unit, slot})
}

func (m *Manager) add(id string, s Slot) bool {
	if m.reader(id) == nil || m.Skip != nil && m.Skip(id) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.want[id] {
		if w == s {
			return false
		}
	}
	m.want[id] = append(m.want[id], s)
	return true
}

func (m *Manager) reader(id string) printer.ChipReader {
	d, ok := m.drivers.Driver(id)
	if !ok {
		return nil
	}
	r, _ := d.(printer.ChipReader)
	return r
}

func free(s printer.State) bool {
	return s == printer.StateIdle || s == printer.StateFinished || s == printer.StateFailed
}

func (m *Manager) auto(ctx context.Context) bool {
	if m.store == nil {
		return true
	}
	v, _ := m.store.Setting(ctx, AutoKey)
	return v != "off"
}

// tick starts the readings that are due.
func (m *Manager) tick(ctx context.Context, now time.Time) {
	on := m.auto(ctx)
	for _, st := range m.hub.Snapshot() {
		if m.Busy != nil && m.Busy(st.ID) {
			m.mu.Lock()
			m.quiet[st.ID] = now.Add(m.after)
			m.mu.Unlock()
			continue
		}
		m.mu.Lock()
		if t, ok := m.booted[st.ID]; ok && st.Online && now.Sub(t) >= m.settle {
			delete(m.booted, st.ID)
			m.mu.Unlock()
			m.listAll(st)
			m.mu.Lock()
		}
		due := len(m.want[st.ID]) > 0 && m.reading[st.ID] == nil && !now.Before(m.quiet[st.ID])
		if due && !on {
			delete(m.want, st.ID)
			due = false
		}
		m.mu.Unlock()
		if due && st.Online && free(st.State) {
			m.next(ctx, st)
		}
	}
}

// listAll asks for every spool of a printer that was switched on, unless its
// AMS reads them by itself.
func (m *Manager) listAll(st printer.Status) {
	r := m.reader(st.ID)
	if r == nil {
		return
	}
	n := 0
	for _, t := range st.Trays {
		if t.Unit >= 0 && !t.Empty && !r.ReadsAtStart(t.Unit) && m.add(st.ID, Slot{t.Unit, t.Slot}) {
			n++
		}
	}
	m.log.Info("chips: the printer was switched on", "printer", st.ID, "to_read", n)
}

// next reads the first wanted slot that can be read now, in the background.
func (m *Manager) next(ctx context.Context, st printer.Status) {
	m.mu.Lock()
	list := append([]Slot(nil), m.want[st.ID]...)
	m.mu.Unlock()
	for _, s := range list {
		switch err := canRead(st, s); {
		case errors.Is(err, ErrLoaded):
			continue // later, when it is unloaded
		case err != nil:
			m.drop(st.ID, s)
			continue
		}
		done, err := m.begin(st.ID)
		if err != nil {
			return
		}
		go func() {
			defer done()
			t, err := m.read(ctx, st.ID, s)
			if ctx.Err() != nil || errors.Is(err, printer.ErrOffline) {
				return // still wanted
			}
			m.drop(st.ID, s)
			m.log.Info("chip read", "printer", st.ID, "unit", s.Unit, "slot", s.Slot, "chip", t.RFID, "type", t.Type,
				"color", t.Color, "err", err)
		}()
		return
	}
}

func (m *Manager) drop(id string, s Slot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rest []Slot
	for _, w := range m.want[id] {
		if w != s {
			rest = append(rest, w)
		}
	}
	if len(rest) == 0 {
		delete(m.want, id)
		return
	}
	m.want[id] = rest
}

func canRead(st printer.Status, s Slot) error {
	if !st.Online {
		return printer.ErrOffline
	}
	if !free(st.State) {
		return ErrBusy
	}
	var tr *printer.Tray
	for i := range st.Trays {
		if t := &st.Trays[i]; t.Unit == s.Unit && t.Slot == s.Slot && t.Unit >= 0 {
			tr = t
		}
	}
	switch {
	case tr == nil:
		return ErrNoSlot
	case tr.Empty:
		return ErrEmpty
	}
	for _, t := range st.Trays {
		if t.Active && !t.Empty && t.Extruder == tr.Extruder {
			return ErrLoaded
		}
	}
	return nil
}

// begin takes the printer for one reading.
func (m *Manager) begin(id string) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reading[id] != nil {
		return nil, ErrReading
	}
	ch := make(chan struct{})
	m.reading[id] = ch
	return func() {
		m.mu.Lock()
		delete(m.reading, id)
		m.mu.Unlock()
		close(ch)
	}, nil
}

// Read has a printer read the chip of one slot now and answers what the slot
// holds after it.
func (m *Manager) Read(ctx context.Context, id string, s Slot) (printer.Tray, error) {
	if m.reader(id) == nil {
		return printer.Tray{}, printer.ErrUnsupported
	}
	st, ok := m.hub.Get(id)
	if !ok {
		return printer.Tray{}, printer.ErrOffline
	}
	if m.Busy != nil && m.Busy(id) {
		return printer.Tray{}, ErrBusy
	}
	if err := canRead(st, s); err != nil {
		return printer.Tray{}, err
	}
	done, err := m.begin(id)
	if err != nil {
		return printer.Tray{}, err
	}
	defer done()
	t, err := m.read(ctx, id, s)
	if err == nil {
		m.drop(id, s)
	}
	m.log.Info("chip read by hand", "printer", id, "unit", s.Unit, "slot", s.Slot, "chip", t.RFID, "type", t.Type,
		"color", t.Color, "err", err)
	return t, err
}

// read sends the command and follows the slot until the AMS is done with it.
func (m *Manager) read(ctx context.Context, id string, s Slot) (printer.Tray, error) {
	r := m.reader(id)
	if r == nil {
		return printer.Tray{}, printer.ErrUnsupported
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := r.ReadChip(c, s.Unit, s.Slot)
	cancel()
	if err != nil {
		return printer.Tray{}, err
	}
	start := time.Now()
	began := false
	var ended time.Time
	for {
		select {
		case <-ctx.Done():
			return printer.Tray{}, ctx.Err()
		case <-time.After(m.poll):
		}
		st, _ := m.hub.Get(id)
		if !st.Online {
			return printer.Tray{}, printer.ErrOffline
		}
		var tr printer.Tray
		found := false
		for _, t := range st.Trays {
			if t.Unit == s.Unit && t.Slot == s.Slot {
				tr, found = t, true
			}
		}
		switch {
		case !found:
		case tr.Empty:
			return tr, ErrEmpty
		case tr.Reading:
			began, ended = true, time.Time{}
		case began && ended.IsZero():
			ended = time.Now()
		case began:
			if time.Since(ended) >= m.linger {
				return tr, nil
			}
		case time.Since(start) > m.noStart:
			return tr, nil // an AMS Lite answers at once and shows nothing
		}
		if time.Since(start) > m.timeout {
			return tr, ErrTimeout
		}
	}
}

// Settle waits until the chip being read on a printer is done; the slots
// after it are left for later. The caller must be Busy with the printer, so
// that no other reading starts.
func (m *Manager) Settle(ctx context.Context, id string) {
	m.mu.Lock()
	ch := m.reading[id]
	m.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

// Wait waits until nothing is left to read on a printer, at most max.
func (m *Manager) Wait(ctx context.Context, id string, max time.Duration) {
	end := time.Now().Add(max)
	for ctx.Err() == nil && time.Now().Before(end) && m.Pending(id) {
		select {
		case <-ctx.Done():
		case <-time.After(m.poll):
		}
	}
}

// Pending reports whether chips of a printer are being read or still to read.
func (m *Manager) Pending(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, on := m.booted[id]
	return on || m.reading[id] != nil || len(m.want[id]) > 0
}
