// Package hub keeps the live state of all printers, derives events from state
// changes and fans updates out to subscribers (web clients, later notifiers).
package hub

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/hms"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/progress"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Message is what subscribers receive.
type Message struct {
	Type    string          `json:"type"`         // "status", "event" or "removed"
	ID      string          `json:"id,omitempty"` // printer id of a "removed" message
	Printer *printer.Status `json:"printer,omitempty"`
	Event   *printer.Event  `json:"event,omitempty"`
}

// Hub is safe for concurrent use.
type Hub struct {
	log   *slog.Logger
	store *store.Store

	mu     sync.RWMutex
	order  []string
	status map[string]printer.Status
	subs   map[chan Message]struct{}
	est    map[string]*progress.Estimator
	meta   map[string]meta

	cat   *hms.Catalog               // error code descriptions, may be nil
	rules map[string]Rule            // farm-wide level overrides by code
	hms   map[string]map[string]bool // active error codes per printer (survives restarts)

	storage  map[string]*printer.StorageUsage // last storage scan per printer
	tasks    map[string]*printer.StorageTask  // running or last storage task per printer
	recMode  map[string]string                // camera recording policy per printer
	rate     map[string]int64                 // measured storage transfer speed per printer
	bed      map[string]*printer.BedJob       // prints waiting to be taken off the bed
	jobPlate map[string]*printer.JobPlate     // the plate each running print is
	spools   map[string]map[SlotRef]printer.SlotSpool
	plate    map[string]*printer.PlateState // build plate on each printer, when known

	// connected is the last recorded online/offline event per printer, so a server
	// restart does not log "printer connected" again for printers that never left.
	connected map[string]bool
	// offSince is when each printer that is offline was last seen online.
	offSince map[string]time.Time
	// unverified holds, per printer, the slots with a spool put in that nobody
	// has named yet (see spools.go).
	unverified map[string]map[slotKey]*unverifiedSlot
	// named is when somebody last said what is in a slot, per printer.
	named map[string]map[slotKey]time.Time
	// clear are the see-through marks kept for printers that do not (seethrough.go).
	clear map[string]map[string]*clearMark
	// checked are the errors a person looked at, per printer and code (checked.go).
	checked map[string]map[string]time.Time
}

// Rule is the farm's decision about one error code.
type Rule struct {
	Level hms.Level
	Note  string
}

// SlotRef names a slot of a printer.
type SlotRef struct{ Unit, Slot, ExtID int }

// meta is user-editable printer data the drivers do not know about.
type meta struct{ label, name string }

// New creates a hub. store may be nil (events are then not persisted).
func New(log *slog.Logger, st *store.Store) *Hub {
	return &Hub{log: log, store: st, status: map[string]printer.Status{}, subs: map[chan Message]struct{}{}, est: map[string]*progress.Estimator{}, meta: map[string]meta{},
		rules: map[string]Rule{}, hms: map[string]map[string]bool{}, storage: map[string]*printer.StorageUsage{}, tasks: map[string]*printer.StorageTask{}, recMode: map[string]string{}, rate: map[string]int64{}, connected: map[string]bool{}, offSince: map[string]time.Time{}, unverified: map[string]map[slotKey]*unverifiedSlot{}}
}

// UseHMS sets the error catalog, the level rules and the error codes that were
// active when the server stopped (so they are not reported again as new).
func (h *Hub) UseHMS(cat *hms.Catalog, rules map[string]Rule, active map[string]map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cat = cat
	if rules != nil {
		h.rules = rules
	}
	if active != nil {
		h.hms = active
	}
}

// UseConnectivity sets the last recorded online state per printer.
func (h *Hub) UseConnectivity(last map[string]store.Connectivity) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, v := range last {
		h.connected[id] = v.Online
		if !v.Online {
			h.offSince[id] = v.At
		}
	}
}

// dropRepeatedConnectivity removes online/offline events that repeat the last
// recorded one. Caller holds h.mu.
func (h *Hub) dropRepeatedConnectivity(id string, evs []printer.Event) []printer.Event {
	out := evs[:0]
	for _, e := range evs {
		if e.Kind == "online" || e.Kind == "offline" {
			on := e.Kind == "online"
			if last, ok := h.connected[id]; ok && last == on {
				continue
			}
			h.connected[id] = on
			if on {
				delete(h.offSince, id)
			} else {
				h.offSince[id] = e.Time
			}
		}
		out = append(out, e)
	}
	return out
}

// SetRule changes the level of an error code (empty level restores the default)
// and re-publishes every printer so clients see the new levels.
func (h *Hub) SetRule(code string, r Rule) {
	h.mu.Lock()
	if r.Level == "" {
		delete(h.rules, code)
	} else {
		h.rules[code] = r
	}
	var changed []printer.Status
	for _, id := range h.order {
		s := h.status[id]
		h.enrich(&s)
		h.status[id] = s
		changed = append(changed, s)
	}
	h.mu.Unlock()
	for i := range changed {
		h.broadcast(Message{Type: "status", Printer: &changed[i]})
	}
}

// level returns the effective level of a code. Caller holds h.mu.
func (h *Hub) level(code string) hms.Level {
	if r, ok := h.rules[code]; ok {
		return r.Level
	}
	return hms.DefaultLevel(code)
}

// slotSuffix is the slot a Creality driver names after the text of an error.
var slotSuffix = regexp.MustCompile(` \(slot \w+\)$`)

// enrich adds descriptions and levels to the error codes. Caller holds h.mu.
func (h *Hub) enrich(s *printer.Status) {
	errs := make([]printer.HMSError, len(s.Errors))
	for i, e := range s.Errors {
		e.Level = string(h.level(e.Code))
		if _, ruled := h.rules[e.Code]; !ruled && e.Own != "" {
			e.Level = e.Own
		}
		var lvl hms.Level
		lvl, e.Checked = h.checkedLevel(s.ID, e.Code, hms.Level(e.Level))
		e.Level = string(lvl)
		e.URL = hms.WikiURL(e.Code)
		e.Note = h.rules[e.Code].Note
		if h.cat != nil && e.Own == "" { // Own: the driver gave text and level
			e.Text = h.cat.HMSText(e.Code)
		}
		if h.cat != nil {
			// The printer's own words are kept when Creality has no text.
			if t, url := h.cat.CrealityText(e.Code); t != "" {
				e.Text, e.URL = t+slotSuffix.FindString(e.Text), url
			}
		}
		errs[i] = e
	}
	s.Errors = errs
	s.PrintErrorText, s.PrintErrorLevel = "", ""
	if s.PrintError != "" {
		lvl, _ := h.checkedLevel(s.ID, s.PrintError, h.level(s.PrintError))
		s.PrintErrorLevel = string(lvl)
		if h.cat != nil {
			if s.PrintErrorText = h.cat.ErrorText(s.PrintError); s.PrintErrorText == "" {
				s.PrintErrorText, _ = h.cat.CrealityText(s.PrintError)
			}
		}
	}
}

// hmsEvents compares the reported error codes with the active set of the printer.
// Ignored codes are tracked but produce no events. Caller holds h.mu.
func (h *Hub) hmsEvents(s printer.Status) []printer.Event {
	if !s.Online || !s.ErrorsKnown {
		return nil // nothing reliable reported; keep the codes active
	}
	active := h.hms[s.ID]
	if active == nil {
		active = map[string]bool{}
		h.hms[s.ID] = active
	}
	now := time.Now()
	var out []printer.Event
	cur := map[string]bool{}
	for _, e := range s.Errors {
		cur[e.Code] = true
		if active[e.Code] {
			continue
		}
		active[e.Code] = true
		if e.Level == string(hms.Ignore) {
			continue
		}
		msg := "HMS " + e.Code
		if e.Text != "" {
			msg = e.Text
		} else if e.Note != "" {
			msg = e.Note + " (HMS " + e.Code + ")"
		}
		out = append(out, printer.Event{PrinterID: s.ID, Time: now, Kind: "hms_error", Message: msg,
			Data: map[string]any{"code": e.Code, "level": e.Level}})
	}
	for code := range active {
		if cur[code] {
			continue
		}
		delete(active, code)
		if h.level(code) == hms.Ignore {
			continue
		}
		msg := "cleared: HMS " + code
		if strings.Count(code, "_") != 3 {
			msg = "cleared: " + code // not a Bambu code
		}
		if h.cat != nil {
			if t := h.cat.HMSText(code); t != "" {
				msg = "cleared: " + t
			} else if t, _ := h.cat.CrealityText(code); t != "" {
				msg = "cleared: " + t
			}
		}
		out = append(out, printer.Event{PrinterID: s.ID, Time: now, Kind: "hms_cleared", Message: msg,
			Data: map[string]any{"code": code}})
	}
	return out
}

// Register adds a printer with its initial offline status.
func (h *Hub) Register(c printer.Config) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.status[c.ID]; !ok {
		h.order = append(h.order, c.ID)
	}
	h.status[c.ID] = printer.NewStatus(c)
	h.meta[c.ID] = meta{label: c.Label, name: c.Name}
}

// Unregister forgets a printer and tells the clients it is gone. Its driver must
// be stopped first, otherwise the next status update brings it back.
func (h *Hub) Unregister(id string) {
	h.mu.Lock()
	_, ok := h.status[id]
	delete(h.status, id)
	delete(h.meta, id)
	delete(h.est, id)
	delete(h.hms, id)
	delete(h.storage, id)
	delete(h.tasks, id)
	delete(h.recMode, id)
	delete(h.rate, id)
	delete(h.connected, id)
	delete(h.unverified, id)
	delete(h.named, id)
	for i, o := range h.order {
		if o == id {
			h.order = append(h.order[:i:i], h.order[i+1:]...)
			break
		}
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "removed", ID: id})
	}
}

// SetMeta changes the label and name shown for a printer and broadcasts it.
func (h *Hub) SetMeta(id, label, name string) bool {
	h.mu.Lock()
	s, ok := h.status[id]
	if ok {
		h.meta[id] = meta{label: label, name: name}
		s.Label, s.Name = label, name
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
	return ok
}

// SetStorage attaches a storage scan result to a printer and broadcasts it.
func (h *Hub) SetStorage(id string, u *printer.StorageUsage) {
	h.mu.Lock()
	s, ok := h.status[id]
	if ok {
		h.storage[id] = u
		s.Storage = u
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// SetStorageTask attaches storage task progress to a printer and broadcasts it.
func (h *Hub) SetStorageTask(id string, t *printer.StorageTask) {
	h.mu.Lock()
	s, ok := h.status[id]
	if ok {
		h.tasks[id] = t
		s.StorageTask = t
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// SetRecordingMode attaches the recording policy to a printer and broadcasts it.
func (h *Hub) SetRecordingMode(id, mode string) {
	h.mu.Lock()
	s, ok := h.status[id]
	if ok {
		h.recMode[id] = mode
		s.RecordingMode = mode
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// SetBedJob marks the print on the bed of a printer (nil = the bed is clear).
func (h *Hub) SetBedJob(id string, b *printer.BedJob) {
	h.mu.Lock()
	if h.bed == nil {
		h.bed = map[string]*printer.BedJob{}
	}
	if b == nil {
		delete(h.bed, id)
	} else {
		h.bed[id] = b
	}
	s, ok := h.status[id]
	if ok {
		s.BedJob = b
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// SetJobPlate records which plate of a slicer project a printer prints now
// (nil: none or not known).
func (h *Hub) SetJobPlate(id string, p *printer.JobPlate) {
	h.mu.Lock()
	if h.jobPlate == nil {
		h.jobPlate = map[string]*printer.JobPlate{}
	}
	if p == nil {
		delete(h.jobPlate, id)
	} else {
		h.jobPlate[id] = p
	}
	s, ok := h.status[id]
	if ok {
		s.JobPlate = p
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// SetSpools attaches what the farm knows of the spools in the slots of a
// printer (see SlotSpool), by slot.
func (h *Hub) SetSpools(id string, spools map[SlotRef]printer.SlotSpool) {
	h.mu.Lock()
	if h.spools == nil {
		h.spools = map[string]map[SlotRef]printer.SlotSpool{}
	}
	h.spools[id] = spools
	s, ok := h.status[id]
	if ok {
		h.attachSpools(&s)
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// attachSpools sets Tray.Spool of a status; the trays are copied, others may
// be reading them. Caller holds h.mu.
func (h *Hub) attachSpools(s *printer.Status) {
	if len(s.Trays) == 0 || len(h.spools[s.ID]) == 0 && !anySpool(s.Trays) {
		return
	}
	trays := append([]printer.Tray(nil), s.Trays...)
	for i := range trays {
		t := &trays[i]
		t.Spool = nil
		x, ok := h.spools[s.ID][SlotRef{t.Unit, t.Slot, t.ExtID}]
		// A slot emptied or read as another spool: what was known is over.
		if ok && !t.Empty && (t.SpoolUUID == "" || x.UUID == "" || t.SpoolUUID == x.UUID) {
			t.Spool = &x
		}
	}
	s.Trays = trays
}

func anySpool(trays []printer.Tray) bool {
	for i := range trays {
		if trays[i].Spool != nil {
			return true
		}
	}
	return false
}

// SetPlate records the build plate on a printer (nil = unknown).
func (h *Hub) SetPlate(id string, p *printer.PlateState) {
	h.mu.Lock()
	if h.plate == nil {
		h.plate = map[string]*printer.PlateState{}
	}
	if p == nil {
		delete(h.plate, id)
	} else {
		h.plate[id] = p
	}
	s, ok := h.status[id]
	if ok {
		s.Plate = p
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// SetTransferRate attaches the measured storage speed to a printer.
func (h *Hub) SetTransferRate(id string, bps int64) {
	h.mu.Lock()
	s, ok := h.status[id]
	if ok {
		h.rate[id] = bps
		s.TransferRate = bps
		h.status[id] = s
	}
	h.mu.Unlock()
	if ok {
		h.broadcast(Message{Type: "status", Printer: &s})
	}
}

// Emit stores and broadcasts an event that does not come from a status change.
func (h *Hub) Emit(ev printer.Event) {
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	if h.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		id, err := h.store.InsertEvent(ctx, ev)
		cancel()
		if err != nil {
			h.log.Error("store event", "err", err)
		}
		ev.ID = id
	}
	h.log.Info("event", "printer", ev.PrinterID, "kind", ev.Kind, "msg", ev.Message)
	h.broadcast(Message{Type: "event", Event: &ev})
}

// Get returns the status of one printer.
func (h *Hub) Get(id string) (printer.Status, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	s, ok := h.status[id]
	return s, ok
}

// Snapshot returns the statuses of all printers in registration order.
// HostTaken reports whether a printer other than selfID is online at host.
// It implements printer.HostCheck.
func (h *Hub) HostTaken(host, selfID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for id, st := range h.status {
		if id != selfID && st.Online && st.Host == host {
			return true
		}
	}
	return false
}

func (h *Hub) Snapshot() []printer.Status {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]printer.Status, 0, len(h.order))
	for _, id := range h.order {
		out = append(out, h.status[id])
	}
	return out
}

// Subscribe returns a channel of updates; call the returned func to unsubscribe.
func (h *Hub) Subscribe() (<-chan Message, func()) {
	ch := make(chan Message, 256)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// UpdateStatus implements printer.Sink.
func (h *Hub) UpdateStatus(s printer.Status) {
	h.mu.Lock()
	m, ok := h.meta[s.ID]
	if !ok {
		h.mu.Unlock() // removed printer: late update from its stopping driver
		return
	}
	s.Label, s.Name = m.label, m.name
	est := h.est[s.ID]
	if est == nil {
		est = &progress.Estimator{}
		h.est[s.ID] = est
	}
	printing := s.Online && s.State == printer.StatePrinting
	if s.ProgressNative {
		s.ProgressRate = 0 // the printer reports fractional progress itself
	} else {
		s.ProgressExact, s.ProgressRate = est.Update(time.Now(), printing, s.Progress, s.RemainingMin)
	}
	h.dropChecked(h.status[s.ID], s)
	h.enrich(&s)
	s.Storage = h.storage[s.ID]
	s.StorageTask = h.tasks[s.ID]
	s.RecordingMode = h.recMode[s.ID]
	s.TransferRate = h.rate[s.ID]
	s.BedJob = h.bed[s.ID]
	s.JobPlate = h.jobPlate[s.ID]
	s.Plate = h.plate[s.ID]
	prev, had := h.status[s.ID]
	h.markSeeThrough(&s)
	events := append(h.dropRepeatedConnectivity(s.ID, diff(prev, s, had)), h.hmsEvents(s)...)
	events = append(events, h.spoolEvents(prev, &s, had)...)
	h.attachSpools(&s)
	if !s.Online {
		s.OfflineSince = h.offSince[s.ID]
	}
	h.status[s.ID] = s
	h.mu.Unlock()

	h.emit(events)
	h.broadcast(Message{Type: "status", Printer: &s})
}

// emit stores, logs and sends events (without h.mu).
func (h *Hub) emit(events []printer.Event) {
	for _, ev := range events {
		ev := ev
		if h.store != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			id, err := h.store.InsertEvent(ctx, ev)
			cancel()
			if err != nil {
				h.log.Error("store event", "err", err)
			}
			ev.ID = id
		}
		h.log.Info("event", "printer", ev.PrinterID, "kind", ev.Kind, "msg", ev.Message)
		h.broadcast(Message{Type: "event", Event: &ev})
	}
}

// MarkUnseen records "offline" at since (the farm server's start) for every
// printer whose last recorded event says online but which has not come online
// since: the server stopped without recording it (computer switched off, a
// crash) and the printer was off when it started again. Without it the
// printer would count as on and idle in the reports.
func (h *Hub) MarkUnseen(since time.Time) {
	h.mu.Lock()
	var events []printer.Event
	for id, on := range h.connected {
		if !on {
			continue
		}
		if _, ok := h.meta[id]; !ok {
			continue // removed printer
		}
		if st, ok := h.status[id]; ok && st.Online {
			continue
		}
		h.connected[id] = false
		h.offSince[id] = since
		events = append(events, printer.Event{PrinterID: id, Time: since, Kind: "offline",
			Message: "printer not seen since the farm server started"})
	}
	h.mu.Unlock()
	h.emit(events)
}

func (h *Hub) broadcast(m Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs {
		select {
		case ch <- m:
		default: // slow client: drop, it will catch up on the next status
		}
	}
}

// diff derives events from the transition prev -> cur.
func diff(prev, cur printer.Status, had bool) []printer.Event {
	if !had {
		return nil
	}
	now := time.Now()
	var out []printer.Event
	add := func(kind, msg string, data map[string]any) {
		out = append(out, printer.Event{PrinterID: cur.ID, Time: now, Kind: kind, Message: msg, Data: data})
	}

	if prev.Host != "" && cur.Host != "" && prev.Host != cur.Host {
		add("address_changed", fmt.Sprintf("address changed %s -> %s", prev.Host, cur.Host),
			map[string]any{"from": prev.Host, "to": cur.Host})
	}

	if prev.Online != cur.Online {
		if cur.Online {
			add("online", "printer connected", nil)
		} else {
			add("offline", "printer disconnected", nil)
		}
		return out
	}
	if !cur.Online {
		return out
	}

	if prev.State != cur.State && prev.State != printer.StateUnknown && cur.State != printer.StateUnknown {
		data := map[string]any{"from": prev.State, "to": cur.State, "job": cur.Job}
		switch cur.State {
		case printer.StatePrinting:
			if prev.State == printer.StatePaused {
				add("print_resumed", "print resumed: "+cur.Job, data)
			} else {
				add("print_started", "print started: "+cur.Job, data)
			}
		case printer.StatePaused:
			add("print_paused", "print paused: "+cur.Job, data)
		case printer.StateFinished:
			if prev.State == printer.StateCalibrating {
				add("calibration_finished", "calibration finished", data)
			} else {
				add("print_finished", "print finished: "+cur.Job, data)
			}
		case printer.StateFailed:
			if printer.Canceled(cur) {
				add("print_canceled", "print stopped by the user: "+cur.Job, data)
			} else {
				add("print_failed", "print failed: "+cur.Job, data)
			}
		case printer.StateCalibrating:
			add("calibrating", "calibration started", data)
		default:
			add("state", fmt.Sprintf("state %s -> %s", prev.State, cur.State), data)
		}
	}

	if cur.PrintError != prev.PrintError && cur.PrintError != "" && cur.PrintErrorLevel != string(hms.Ignore) {
		msg := "print error " + cur.PrintError
		if cur.PrintErrorText != "" {
			msg = "print error: " + cur.PrintErrorText
		}
		add("print_error", msg, map[string]any{"code": cur.PrintError})
	}
	// HMS codes are compared with the persistent active set in hmsEvents.
	return out
}
