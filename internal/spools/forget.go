package spools

import (
	"context"
	"errors"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/operator"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// An AMS (a Creality CFS too) keeps the description of a spool that left a slot and gives it to the
// next one without a chip, also after the printer was off. It takes no
// description for an empty slot (tried on an H2S), so the farm notes that the
// old one is over and clears it when a spool is in the slot again.

const (
	// outTime: a spool back sooner than this is taken for the same one.
	outTime = 10 * time.Second
	// calmTime: the AMS reads no spool and the printer is free for this long
	// before a slot is cleared. After the switch-on it reads one after another.
	calmTime = 15 * time.Second
	// blankTime: a slot without a description for longer gets one from a
	// person, unless it is the old one: a Creality CFS gives that back some
	// 35 s after the spool is in, lateTime at most.
	blankTime = 5 * time.Second
	lateTime  = 90 * time.Second
	// clearTries: then the slot only stays "not confirmed".
	clearTries = 3
)

// left tells whether the description of the slot is over for the spool put in
// now: the one before ran out, was gone when the printer came on, or was out for
// long enough.
func (c *stay) left(now time.Time) bool {
	return !c.In && !c.Since.IsZero() && (c.Ended || now.Sub(c.Since) >= outTime)
}

// renamed: what the printer says of the slot now comes from a person, on its
// screen or in a slicer. calm is for how long the slots were left alone.
func (c *stay) renamed(t printer.Tray, calm time.Duration) bool {
	switch {
	case t.Unidentified || t.Type == "":
		return false
	case c.Type != "":
		return c.Type != t.Type || c.Color != t.Color && !unmarked(c.Color, t.Color)
	case calm <= blankTime:
		return false
	}
	return calm > lateTime || t.Type != c.WasType || t.Color != c.WasColor && !unmarked(c.WasColor, t.Color)
}

// unmarked: the printer gives back the colour of a see-through filament without
// the mark, which it does not keep (a Creality CFS); nobody renamed the slot.
func unmarked(was, now string) bool {
	return colorlab.SeeThrough(was) && !colorlab.SeeThrough(now) && colorlab.Solid(was) == colorlab.Solid(now)
}

// ended notes that the spool g of a slot ran out. Another one may be in the
// slot already, put in too fast to be told from the same one. s.mu is held.
func (s *Service) ended(id string, p *printerState, k string, g *gone, now time.Time) {
	c := p.Slots[k]
	switch {
	case c == nil || p.Run.has(k) || c.Since.Before(g.At):
	case !c.In:
		c.Ended = true
	case !c.Old && c.Spool == "" && !s.named(id, k, c):
		s.doubt(id, k, c, c.Since)
	}
}

// named: a person said what is in the slot since the spool was put in.
func (s *Service) named(id, k string, c *stay) bool {
	r, from := refOf(k), c.Since
	if c.OldAt.After(from) {
		from = c.OldAt
	}
	return s.hub.SlotNamedAt(id, r.Unit, r.Slot, r.ExtID).After(from)
}

// doubt notes that the printer's description of a slot is not of the spool in
// it. s.mu is held.
func (s *Service) doubt(id, k string, c *stay, now time.Time) {
	r := refOf(k)
	if r.Unit < 0 {
		return // a holder keeps nothing by itself
	}
	c.Old, c.OldAt, c.clears = true, now, 0
	s.hub.MarkSlotUnsure(id, r.Unit, r.Slot, r.ExtID, c.WasType, c.WasColor)
}

// settleOld clears the slots whose description is of an earlier spool, once
// the printer is free and has read all it can. It reports whether something
// changed. s.mu is held; the printer is told in the background.
func (s *Service) settleOld(id string, p *printerState, st printer.Status) bool {
	now := s.now()
	calm := st.Online && !operator.Busy(st) && s.slots != nil && !p.clearing && (p.Run == nil || !p.Run.setting) &&
		!s.slots.SlotsBusy(id) && !s.slots.ChipsPending(id)
	for _, t := range st.Trays {
		calm = calm && !t.Reading
	}
	if !calm || p.calm.IsZero() {
		p.calm = now
		return false
	}
	if now.Sub(p.calm) < calmTime {
		return false
	}
	changed := false
	var todo []string
	for _, t := range st.Trays {
		k := key(t.Unit, t.Slot, t.ExtID)
		c := p.Slots[k]
		if c == nil || !c.Old || !c.In || t.Empty || p.Run.has(k) {
			continue
		}
		switch {
		case st.Brand != "bambu" && t.Unidentified && now.Sub(p.calm) < lateTime:
			// The old description may still come.
		case t.SpoolUUID != "" || t.RFID || t.Unidentified || t.Type == "" || s.named(id, k, c):
			// Known by now, or the printer says itself that it does not know.
			c.Old, changed = false, true
			if t.Unidentified || t.Type == "" {
				// Also when it did as told and said so too late (an A2L takes 8 s).
				s.hub.MarkSlotUnknown(id, t.Unit, t.Slot, t.ExtID)
				c.Type, c.Color, c.WasType, c.WasColor = "", "", "", ""
			}
		case c.clears < clearTries:
			c.clears++
			todo = append(todo, k)
		}
	}
	if len(todo) > 0 {
		p.clearing = true
		go s.clearSlots(id, p, todo)
	}
	return changed
}

func (s *Service) clearSlots(id string, p *printerState, keys []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, k := range keys {
		r := refOf(k)
		s.mu.Lock()
		c := p.Slots[k]
		ok := c != nil && c.In && c.Old && !s.named(id, k, c)
		s.mu.Unlock()
		if st, on := s.hub.Get(id); !ok || !on || operator.Busy(st) {
			continue
		}
		err := s.slots.ClearSlot(ctx, id, r.Unit, r.Slot)
		s.log.Info("slot cleared: the description was of an earlier spool", "printer", id, "slot", k, "err", err)
		s.mu.Lock()
		if c := p.Slots[k]; c != nil && c.In {
			switch {
			case err == nil:
				// What a person says from here on is a new name.
				s.hub.MarkSlotUnknown(id, r.Unit, r.Slot, r.ExtID)
				c.Old = false
				c.Type, c.Color, c.WasType, c.WasColor = "", "", "", ""
			case errors.Is(err, printer.ErrUnsupported):
				c.clears = clearTries
			}
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	p.clearing, p.calm = false, time.Time{}
	s.save(ctx)
	s.mu.Unlock()
}

// forgetFake leaves no made-up colour behind: a slot of the leftovers mode
// that nobody can say the real filament of is cleared after it. s.mu is held.
func (s *Service) forgetFake(ctx context.Context, id string, p *printerState, run *Leftovers) {
	now := s.now()
	for _, k := range run.Slots {
		c := p.Slots[k]
		if c == nil || !c.In || run.real[k] || c.Color != run.Color || c.True != nil && c.True.Color != store.AnyColor {
			continue
		}
		s.tell(ctx, id, k, c)
		c.True, c.Ask = nil, false
		s.doubt(id, k, c, now)
	}
}
