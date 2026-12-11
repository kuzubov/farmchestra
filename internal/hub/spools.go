package hub

import (
	"fmt"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Spool changes. An AMS does not always tell a new spool from the old one: it
// keeps the description of an emptied slot and gives it back when filament is
// put in again, and it does not read the tag of a spool put in during a print.
// The slot sensor does not lie, so a slot that went empty and came back holds
// a spool nobody has named yet, unless its tag was read.

type slotKey struct{ unit, slot, ext int }

func keyOf(t printer.Tray) slotKey { return slotKey{t.Unit, t.Slot, t.ExtID} }

// desc is what the printer says a slot holds.
type desc struct{ typ, color, profile string }

func descOf(t printer.Tray) desc { return desc{t.Type, t.Color, t.ProfileID} }

// An AMS takes a few seconds to take in a new spool and read its tag (an AMS
// 2 Pro pulls it back and forth for about 15 s). The insert is announced when
// the printer says it is done, after minSettle at least; settleTime caps the
// wait for printers that never say so.
const (
	minSettle  = 2 * time.Second
	settleTime = 90 * time.Second
)

// unverifiedSlot is a spool put in while the farm watched, until its tag is
// read or somebody names it.
type unverifiedSlot struct {
	desc      desc      // what the printer showed for it last
	since     time.Time // when it was put in
	announced bool      // the "spool put in" event is out
	// unknown: announced while the printer did not know the filament; a
	// description it gets later was given by a person (printer screen, slicer).
	unknown bool
}

// spoolEvents compares the slots of prev and cur, records spools taken out and
// put in, and marks cur's trays that hold a spool nobody has named.
// Caller holds h.mu.
func (h *Hub) spoolEvents(prev printer.Status, cur *printer.Status, had bool) []printer.Event {
	marks := h.unverified[cur.ID]
	if !cur.Online {
		return nil // keep the marks: the slots are unknown while offline
	}
	var out []printer.Event
	now := time.Now()
	watched := had && prev.Online
	before := map[slotKey]printer.Tray{}
	for _, t := range prev.Trays {
		before[keyOf(t)] = t
	}
	for i := range cur.Trays {
		t := &cur.Trays[i]
		k := keyOf(*t)
		old, seen := before[k]
		switch {
		case t.Empty:
			if marks != nil {
				delete(marks, k)
			}
			if watched && seen && !old.Empty {
				out = append(out, h.spoolEvent(*cur, "spool_removed", "spool taken out of "+slotName(*cur, *t), *t))
			}
			continue
		case watched && seen && old.Empty:
			if marks == nil {
				marks = map[slotKey]*unverifiedSlot{}
				h.unverified[cur.ID] = marks
			}
			marks[k] = &unverifiedSlot{desc: descOf(*t), since: now}
		}
		m := marks[k]
		if m == nil {
			continue
		}
		d := descOf(*t)
		named := t.RFID || (d != m.desc && d.typ != "" && (m.desc.typ != "" || m.unknown))
		age := now.Sub(m.since)
		if !m.announced && ((!t.Reading && age >= minSettle) || age >= settleTime) {
			// The AMS has read the tag, or had its time to.
			m.announced = true
			msg := "spool put in " + slotName(*cur, *t) + ": "
			switch {
			case t.RFID:
				msg += trayText(*t)
			case t.Unidentified || t.Type == "":
				msg += "unknown filament (no tag)"
				m.unknown = true
			default:
				msg += "no tag, the printer shows the slot's last filament " + trayText(*t) + ": not confirmed"
			}
			out = append(out, h.spoolEvent(*cur, "spool_inserted", msg, *t))
		}
		if named {
			// The tag says what it is, or someone named it on the printer's
			// screen or in a slicer. A change from no description to one is
			// the AMS giving back the old one, not a name - unless the slot
			// was already announced as unknown.
			delete(marks, k)
			continue
		}
		m.desc = d
		t.Unverified = true
	}
	return out
}

// MarkSlotNamed clears the "nobody named it" mark of a slot, after the farm
// told the printer what the slot holds.
func (h *Hub) MarkSlotNamed(id string, unit, slot, ext int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.unverified[id]; m != nil {
		delete(m, slotKey{unit, slot, ext})
	}
	if s, ok := h.status[id]; ok {
		for i := range s.Trays {
			if t := s.Trays[i]; t.Unit == unit && t.Slot == slot && t.ExtID == ext {
				s.Trays[i].Unverified = false
			}
		}
	}
}

func (h *Hub) spoolEvent(s printer.Status, kind, msg string, t printer.Tray) printer.Event {
	data := map[string]any{"unit": t.Unit, "slot": t.Slot, "slot_name": slotName(s, t), "rfid": t.RFID,
		"unidentified": t.Unidentified, "type": t.Type, "color": t.Color, "profile_id": t.ProfileID, "state": s.State}
	if t.ExtID != 0 {
		data["ext_id"] = t.ExtID
	}
	if t.TagUID != "" {
		data["tag_uid"] = t.TagUID
	}
	if s.State == printer.StatePrinting || s.State == printer.StatePaused || s.State == printer.StatePreparing {
		data["job"] = s.Job
	}
	return printer.Event{PrinterID: s.ID, Time: time.Now(), Kind: kind, Message: msg, Data: data}
}

// slotName is the name a person sees on the printer (A3 on Bambu, 1C on a
// Creality CFS), "external spool" for a holder.
func slotName(s printer.Status, t printer.Tray) string {
	if t.Unit < 0 {
		return "external spool"
	}
	return printer.SlotName(s, t)
}

func trayText(t printer.Tray) string {
	switch {
	case t.Unidentified || t.Type == "":
		return "unknown filament"
	case t.Brand != "":
		return fmt.Sprintf("%s #%s", t.Brand, t.Color)
	}
	return fmt.Sprintf("%s #%s", t.Type, t.Color)
}
