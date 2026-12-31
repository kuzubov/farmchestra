package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// See-through filament. "Red" and "transparent red" have one tint, so the
// colour of a see-through filament carries a mark (colorlab.Hex). Bambu Lab
// printers have a place for it in the slot description; a Creality CFS has
// none. For a slot the farm described, the mark is kept here and put back on
// what the printer reports, as long as that is the same tint and the spool
// stays in: the printer's word goes first.

const clearKey = "slots.see_through"

// markGrace is how long a printer may show the old description of a slot after
// it was told a new one.
const markGrace = 2 * time.Minute

type clearMark struct {
	Color string    `json:"color"` // the tint, #RRGGBB
	At    time.Time `json:"at"`
}

func clearSlot(unit, slot int) string { return fmt.Sprintf("%d:%d", unit, slot) }

// WriteSlot tells a printer what a slot holds and keeps the see-through mark.
func (h *Hub) WriteSlot(ctx context.Context, id string, d printer.SlotSetter, set printer.SlotSetting) error {
	k := clearSlot(set.Unit, set.Slot)
	var m *clearMark
	if colorlab.SeeThrough(set.Color) {
		m = &clearMark{Color: colorlab.Solid(set.Color), At: time.Now()}
	}
	h.mu.Lock()
	h.loadClear()
	old := h.clear[id][k]
	h.setClear(id, k, m) // before the printer reports the slot
	h.mu.Unlock()
	err := d.SetSlot(ctx, set)
	if err != nil && !errors.Is(err, printer.ErrNoAck) {
		h.mu.Lock()
		if h.clear[id][k] == m {
			h.setClear(id, k, old)
		}
		h.mu.Unlock()
	}
	return err
}

// markSeeThrough puts the marks on the slots of a status. Caller holds h.mu.
func (h *Hub) markSeeThrough(s *printer.Status) {
	h.loadClear()
	if !s.Online || len(h.clear[s.ID]) == 0 {
		return
	}
	trays := append([]printer.Tray(nil), s.Trays...)
	for i := range trays {
		t := &trays[i]
		k := clearSlot(t.Unit, t.Slot)
		m := h.clear[s.ID][k]
		if m == nil || t.Unit < 0 {
			continue
		}
		switch {
		case t.Empty || t.RFID || colorlab.SeeThrough(t.Color):
			h.setClear(s.ID, k, nil) // taken out, or the printer says it itself
		case t.Color == "":
			// not told yet
		case colorlab.Solid(t.Color) == m.Color:
			t.Color = colorlab.Code(t.Color + "80")
		case time.Since(m.At) > markGrace:
			h.setClear(s.ID, k, nil) // described anew at the printer
		}
	}
	s.Trays = trays
}

// loadClear reads the kept marks once. Caller holds h.mu.
func (h *Hub) loadClear() {
	if h.clear != nil {
		return
	}
	h.clear = map[string]map[string]*clearMark{}
	if h.store == nil {
		return
	}
	v, err := h.store.Setting(context.Background(), clearKey)
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &h.clear)
	}
	if err != nil {
		h.log.Warn("see-through marks of the slots", "err", err)
	}
}

// setClear changes a mark (nil: none) and stores all. Caller holds h.mu.
func (h *Hub) setClear(id, k string, m *clearMark) {
	if h.clear[id][k] == m {
		return
	}
	if m == nil {
		delete(h.clear[id], k)
	} else {
		if h.clear[id] == nil {
			h.clear[id] = map[string]*clearMark{}
		}
		h.clear[id][k] = m
	}
	if h.store == nil {
		return
	}
	b, err := json.Marshal(h.clear)
	if err == nil {
		err = h.store.SetSetting(context.Background(), clearKey, string(b))
	}
	if err != nil {
		h.log.Warn("see-through marks of the slots", "err", err)
	}
}
