package operator

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// PendingSlot is a slot description a person set while the printer was
// printing: the farm tells the printer when the print is over (a slot is not
// set during a print). They are kept in the database (settings), so a server
// restart does not lose them.
type PendingSlot struct {
	PrinterID string    `json:"printer_id"`
	Unit      int       `json:"unit"`
	Slot      int       `json:"slot"`
	Type      string    `json:"type"`
	Color     string    `json:"color"`
	ProfileID string    `json:"profile_id"`
	Label     string    `json:"label"` // what the person chose, e.g. "PLA blue"
	At        time.Time `json:"at"`

	set printer.SlotSetting
}

// Busy tells whether a printer is printing now (a slot is then set later).
func Busy(st printer.Status) bool { return busy(st.State) }

// SetLater keeps a slot setting for when the printer is idle again; a newer
// one for the same slot replaces it. Kept in memory only.
func (s *Service) SetLater(printerID, label string, set printer.SlotSetting) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingSlots[printerID] == nil {
		s.pendingSlots[printerID] = map[slotRef]*PendingSlot{}
	}
	s.pendingSlots[printerID][slotRef{set.Unit, set.Slot, 0}] = &PendingSlot{PrinterID: printerID, Unit: set.Unit,
		Slot: set.Slot, Type: set.Type, Color: set.Color, ProfileID: set.ProfileID, Label: label, At: time.Now(), set: set}
	s.hub.NoteSlotNamed(printerID, set.Unit, set.Slot)
	s.log.Info("operator: slot set later", "printer", printerID, "unit", set.Unit, "slot", set.Slot, "filament", label)
	s.savePendingLocked()
}

// pendingKey is the settings key the slot settings waiting for their printer
// are kept under.
const pendingKey = "operator.pending_slots"

type savedPending struct {
	PendingSlot
	Set printer.SlotSetting `json:"set"`
}

// savePendingLocked writes the waiting slot settings to the database; s.mu
// is held.
func (s *Service) savePendingLocked() {
	if s.store == nil {
		return
	}
	list := []savedPending{}
	for _, m := range s.pendingSlots {
		for _, p := range m {
			list = append(list, savedPending{*p, p.set})
		}
	}
	b, _ := json.Marshal(list)
	if err := s.store.SetSetting(context.Background(), pendingKey, string(b)); err != nil {
		s.log.Error("operator: save waiting slot settings", "err", err)
	}
}

// loadPending reads the slot settings that waited when the server stopped.
func (s *Service) loadPending(ctx context.Context) {
	v, err := s.store.Setting(ctx, pendingKey)
	if err != nil || v == "" {
		return
	}
	var list []savedPending
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		s.log.Error("operator: read waiting slot settings", "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range list {
		p := x.PendingSlot
		p.set = x.Set
		if s.pendingSlots[p.PrinterID] == nil {
			s.pendingSlots[p.PrinterID] = map[slotRef]*PendingSlot{}
		}
		s.pendingSlots[p.PrinterID][slotRef{p.Unit, p.Slot, 0}] = &p
		s.hub.NoteSlotNamed(p.PrinterID, p.Unit, p.Slot)
	}
	if len(list) > 0 {
		s.log.Info("operator: waiting slot settings loaded", "count", len(list))
	}
}

// DropLater forgets a slot setting not told to the printer yet.
func (s *Service) DropLater(printerID string, unit, slot int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pendingSlots[printerID], slotRef{unit, slot, 0})
	s.savePendingLocked()
}

// PendingSlots are the slot settings waiting for their printer.
func (s *Service) PendingSlots() []PendingSlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []PendingSlot{}
	for _, m := range s.pendingSlots {
		for _, p := range m {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// applyPending tells an idle printer the slot settings kept for it. A slot
// emptied or holding a tagged spool meanwhile is skipped.
func (s *Service) applyPending(ctx context.Context, st printer.Status, list []*PendingSlot) {
	st = s.afterChips(ctx, st)
	for _, p := range list {
		tr, ok := tray(st, slotRef{p.Unit, p.Slot, 0})
		if !ok || tr.Empty || tr.RFID {
			s.log.Info("operator: slot setting dropped", "printer", st.ID, "unit", p.Unit, "slot", p.Slot, "empty", tr.Empty, "tag", tr.RFID)
			continue
		}
		err := s.writeSlot(ctx, st.ID, p.set)
		s.log.Info("operator: slot set after the print", "printer", st.ID, "unit", p.Unit, "slot", p.Slot, "filament", p.Label, "err", err)
		if err == nil {
			s.hub.MarkSlotNamed(st.ID, p.Unit, p.Slot, 0)
		}
	}
}

// writeSlot tells the printer what a slot holds.
func (s *Service) writeSlot(ctx context.Context, printerID string, set printer.SlotSetting) error {
	if s.setSlot != nil {
		return s.setSlot(ctx, printerID, set)
	}
	d, ok := s.drivers.Driver(printerID)
	if !ok {
		return printer.ErrOffline
	}
	setter, ok := d.(printer.SlotSetter)
	if !ok {
		return printer.ErrUnsupported
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return s.hub.WriteSlot(c, printerID, setter, set)
}
