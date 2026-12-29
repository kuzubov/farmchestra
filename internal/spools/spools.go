// Package spools counts the filament of single spools. A spool is known by the
// id in its chip, so its count goes on in any slot of any printer; a spool
// without a chip looks like every other one of its colour and is only counted
// by material and colour (package manage). Where a printer cannot read the
// chip (another maker's AMS), a person can say which known spool it is.
//
// Every print is booked in parts, one per spool that fed it: a new part starts
// when the printer goes on with the next spool. The end of a spool is the one
// moment its true weight is known: the count is compared with it there.
//
// The farm counts by itself: a spool seen for the first time holds what its
// chip says, and the prints are taken off. What an AMS measures is rough (an
// AMS Lite measures nothing), it only tells when a "new" spool was not new.
package spools

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/operator"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

const (
	stateKey  = "spools.slots"
	seededKey = "spools.seeded"
	refresh   = 10 * time.Second
	// sameColor: colours of the same filament in two slots (delta E).
	sameColor = 12.0
	// tailTime is how long the tail of a spool can go on feeding after it left
	// the slot sensor (8 minutes seen): a runout reported later is not of it.
	tailTime = time.Hour
	// The correction learned from used up spools: from how many, and which
	// counts are believable (the rest had prints the farm did not see).
	minLearn = 3
	learnLow = 0.75
	learnTop = 1.35
	// minStart: a spool followed from less than this says little.
	minStart = 300
	// usedBefore: an AMS that first measures this share of a spool less than
	// counted says it was not new. Its readings are rough.
	usedBefore = 0.2
)

// stay is what is in one slot, since when.
type stay struct {
	Since time.Time `json:"since"`
	In    bool      `json:"in"`
	Spool string    `json:"spool,omitempty"`
	// Picked: a person named the spool.
	Picked bool   `json:"picked,omitempty"`
	Type   string `json:"type,omitempty"`
	Color  string `json:"color,omitempty"`
	// True is what is really in the slot when the printer was told something
	// else (leftovers mode), for the prints since TrueFrom; Ask: a person has
	// to say it.
	True     *Filament `json:"true,omitempty"`
	TrueFrom time.Time `json:"true_from,omitzero"`
	Ask      bool      `json:"ask,omitempty"`
	// Ended (an empty slot): the spool before ran out, or the slot was empty
	// when the printer came on.
	Ended bool `json:"ended,omitempty"`
	// Old: what the printer says of the slot is of an earlier spool, noted at
	// OldAt (forget.go).
	Old   bool      `json:"old,omitempty"`
	OldAt time.Time `json:"old_at,omitzero"`
	// WasType, WasColor: what the slot held before, as the printer knew it.
	WasType  string `json:"was_type,omitempty"`
	WasColor string `json:"was_color,omitempty"`

	clears int // how often the printer was told to forget it
}

// gone is the spool that left a slot during a print, while its tail may still
// feed: the printer reports the end minutes later, when another spool may
// already be in the slot.
type gone struct {
	stay
	At time.Time `json:"at"`
	// Fed: the slot was feeding when the filament left it.
	Fed bool `json:"fed"`
	// Out: booked as used up.
	Out bool `json:"out"`
}

type printerState struct {
	Slots map[string]*stay `json:"slots"`
	Gone  map[string]*gone `json:"gone,omitempty"`
	// Active is the slot that fed last.
	Active string     `json:"active,omitempty"`
	Run    *Leftovers `json:"run,omitempty"`

	watched bool
	codes   map[string]bool
	// calm: since when nothing goes on in the slots; clearing: slots are
	// being cleared.
	calm     time.Time
	clearing bool
	shown    map[hub.SlotRef]printer.SlotSpool
}

// Service follows the slots of all printers.
type Service struct {
	log   *slog.Logger
	hub   *hub.Hub
	store *store.Store
	now   func() time.Time
	slots Slots

	mu       sync.Mutex
	printers map[string]*printerState
}

// New creates the service.
func New(log *slog.Logger, h *hub.Hub, st *store.Store) *Service {
	return &Service{log: log, hub: h, store: st, now: time.Now, printers: map[string]*printerState{}}
}

// Load reads what was in the slots when the server stopped and, the first
// time, the spools recorded with earlier prints.
func (s *Service) Load(ctx context.Context) {
	if err := s.seed(ctx); err != nil {
		s.log.Error("spools: earlier prints", "err", err)
	}
	v, err := s.store.Setting(ctx, stateKey)
	if err != nil || v == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := json.Unmarshal([]byte(v), &s.printers); err != nil {
		s.log.Error("spools: saved slots", "err", err)
		s.printers = map[string]*printerState{}
	}
	for id, p := range s.printers {
		if p == nil {
			delete(s.printers, id)
		}
	}
}

// Run follows the hub until ctx ends.
func (s *Service) Run(ctx context.Context) {
	updates, unsubscribe := s.hub.Subscribe()
	defer unsubscribe()
	tick := time.NewTicker(refresh)
	defer tick.Stop()
	for _, st := range s.hub.Snapshot() {
		s.onStatus(ctx, st)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Refresh(ctx)
		case m, ok := <-updates:
			if !ok {
				return
			}
			if m.Type == "status" && m.Printer != nil {
				s.onStatus(ctx, *m.Printer)
			}
		}
	}
}

func key(unit, slot, ext int) string {
	return strconv.Itoa(unit) + ":" + strconv.Itoa(slot) + ":" + strconv.Itoa(ext)
}

func refOf(k string) hub.SlotRef {
	var n [3]int
	for i, p := range strings.SplitN(k, ":", 3) {
		n[i], _ = strconv.Atoi(p)
	}
	return hub.SlotRef{Unit: n[0], Slot: n[1], ExtID: n[2]}
}

// runoutCode: "AMS A Slot 1 filament has run out" (purging, switched to the
// next slot, or waiting for a new spool); 07 = AMS, 18 = AMS HT.
var runoutCode = regexp.MustCompile(`^(07|18)([0-9A-F]{2})_2([0-3])00_(0003_0001|0003_0002|0002_0001)$`)

func codeSlot(code string) (string, bool) {
	m := runoutCode.FindStringSubmatch(strings.ToUpper(code))
	if m == nil {
		return "", false
	}
	unit, _ := strconv.ParseInt(m[2], 16, 32)
	slot, _ := strconv.Atoi(m[3])
	if m[1] == "18" {
		unit += 128
	}
	return key(int(unit), slot, 0), true
}

func inPrint(s printer.State) bool {
	return s == printer.StatePrinting || s == printer.StatePaused || s == printer.StatePreparing
}

func alike(aType, aColor, bType, bColor string) bool {
	return aType != "" && strings.EqualFold(aType, bType) && aColor != "" && bColor != "" &&
		colorlab.Distance(aColor, bColor) <= sameColor
}

func (s *Service) onStatus(ctx context.Context, st printer.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.printers[st.ID]
	if p == nil {
		p = &printerState{}
		s.printers[st.ID] = p
	}
	if p.Slots == nil {
		p.Slots = map[string]*stay{}
	}
	if p.Gone == nil {
		p.Gone = map[string]*gone{}
	}
	if !st.Online {
		p.watched, p.calm = false, time.Time{}
		return
	}
	if len(st.Trays) == 0 {
		return
	}
	now := s.now()
	changed := false
	printing := inPrint(st.State)
	if !printing && len(p.Gone) > 0 {
		p.Gone, changed = map[string]*gone{}, true
	}

	var feeds []store.SpoolFeed
	haveFeeds := false
	openFeeds := func() []store.SpoolFeed {
		if !haveFeeds {
			haveFeeds = true
			var err error
			if feeds, err = s.store.OpenFeeds(ctx, st.ID); err != nil {
				s.log.Error("spools: feeds", "printer", st.ID, "err", err)
			}
		}
		return feeds
	}

	progress := float64(st.Progress)
	if st.ProgressExact > 0 {
		progress = st.ProgressExact
	}

	// 1. Spools taken out and put in.
	seen := map[string]bool{}
	for _, t := range st.Trays {
		k := key(t.Unit, t.Slot, t.ExtID)
		seen[k] = true
		cur := p.Slots[k]
		if cur == nil {
			cur = &stay{Since: now}
			p.Slots[k] = cur
		}
		switch {
		case t.Empty:
			if !cur.In {
				if !p.watched && !cur.Ended {
					cur.Ended, changed = true, true
				}
				continue
			}
			s.tell(ctx, st.ID, k, cur)
			if p.watched && printing {
				old := p.Gone[k]
				// The K2 says that a spool ran out before the slot is empty.
				out := old != nil && old.Out && old.Since.Equal(cur.Since)
				p.Gone[k] = &gone{stay: *cur, At: now, Fed: p.Active == k, Out: out}
			}
			g := p.Gone[k]
			was := stay{Since: now, Ended: !p.watched || g != nil && g.Out, WasType: cur.Type, WasColor: cur.Color}
			if was.WasType == "" {
				was.WasType, was.WasColor = cur.WasType, cur.WasColor
			}
			*cur = was
			changed = true
			continue
		case !cur.In:
			var plan *Filament
			if p.Run.has(k) {
				plan = p.Run.take(p, k, printing)
			}
			old := cur.left(now)
			*cur = stay{Since: now, In: true, WasType: cur.WasType, WasColor: cur.WasColor}
			changed = true
			p.calm = now // it is read from here on
			if old && !p.Run.has(k) {
				s.doubt(st.ID, k, cur, now)
			}
			if p.watched && printing {
				s.nextFeed(ctx, openFeeds(), k, k, progress, now)
				haveFeeds = false
			}
			if p.Run.has(k) {
				s.putIn(ctx, st.ID, p, k, plan)
			}
		case !p.watched && t.SpoolUUID == "" && cur.Spool != "" && !cur.Picked && cur.True == nil:
			// Not seen for a while and not read yet: may be another spool.
			*cur = stay{Since: now, In: true}
			changed = true
		}
		if cur.Old {
			switch {
			case t.SpoolUUID != "", t.RFID, s.named(st.ID, k, cur), cur.renamed(t, now.Sub(p.calm)):
				// The chip says what it is, or a person: in the farm, on the
				// printer's screen or in a slicer.
				cur.Old, changed = false, true
			case !t.Unverified:
				r := refOf(k) // the farm was restarted
				s.hub.MarkSlotUnsure(st.ID, r.Unit, r.Slot, r.ExtID, cur.WasType, cur.WasColor)
			}
		}
		if !t.Unidentified && t.Type != "" && (cur.Type != t.Type || cur.Color != t.Color) {
			cur.Type, cur.Color = t.Type, t.Color
			changed = true
		}
		if t.SpoolUUID != "" {
			if s.read(ctx, st, t, cur, p.watched, now) {
				changed = true
			}
		}
	}
	for k := range p.Slots {
		if !seen[k] {
			delete(p.Slots, k)
			changed = true
		}
	}

	// 2. The printer goes on from another slot: the spool before is used up.
	if st.State == printer.StatePrinting {
		for _, t := range st.Trays {
			k := key(t.Unit, t.Slot, t.ExtID)
			if !t.Active || t.Empty {
				continue
			}
			for from, g := range p.Gone {
				if from == k || !g.Fed || p.Slots[k] == nil ||
					!(p.Run.has(from) && p.Run.has(k)) && !alike(g.Type, g.Color, t.Type, t.Color) {
					continue
				}
				// A print not sent by the farm may have no parts to go on with,
				// or none whose slot is known.
				direct := !slices.ContainsFunc(openFeeds(), func(f store.SpoolFeed) bool { return f.Unit > -2 })
				if s.nextFeed(ctx, openFeeds(), from, k, progress, now) || direct {
					haveFeeds = false
					s.usedUp(ctx, st, from, g, now)
					s.ended(st.ID, p, from, g, now)
					changed = true
				}
			}
			if p.Active != k {
				p.Active, changed = k, true
				p.Run.release()
			}
		}
	}

	// 3. The printer says a spool ran out.
	codes := map[string]bool{}
	for _, e := range st.Errors {
		codes[e.Code] = true
		k, ok := codeSlot(e.Code)
		if !ok || !p.watched || p.codes[e.Code] || p.Slots[k] == nil {
			continue
		}
		// A spool that ends leaves its slot empty minutes before the printer
		// says so. An H2S also says it at a colour change with the spool in
		// its slot all the time: that spool is not used up.
		if g := p.Gone[k]; (g == nil || now.Sub(g.At) > tailTime) && p.Slots[k].In {
			s.log.Info("the printer says a spool ran out, but its slot never got empty: not counted", "printer", st.ID, "slot", k, "code", e.Code)
			continue
		}
		s.runout(ctx, st, p, k, openFeeds, progress, now)
		haveFeeds, changed = false, true
	}
	if r := st.Runout; r != nil {
		// A Creality CFS names the slot, minutes before the print stops for it.
		codes["pause"] = true
		if k := key(r.Unit, r.Slot, 0); p.watched && !p.codes["pause"] && p.Slots[k] != nil {
			s.runout(ctx, st, p, k, openFeeds, progress, now)
			haveFeeds, changed = false, true
		}
	} else if st.State == printer.StatePaused && p.Active != "" {
		// Without the slot: "filament ran out, insert a new one" and a pause.
		waits := strings.HasSuffix(st.PrintError, "_8011")
		if st.Brand != "bambu" {
			waits = operator.Runout(st)
		}
		if waits {
			codes["pause"] = true
			if p.watched && !p.codes["pause"] {
				s.runout(ctx, st, p, p.Active, openFeeds, progress, now)
				haveFeeds, changed = false, true
			}
		}
	}
	if st.ErrorsKnown || st.Brand != "bambu" || p.codes == nil {
		p.codes = codes
	}
	p.watched = true
	if s.settleOld(st.ID, p, st) {
		changed = true
	}
	if changed {
		s.save(ctx)
		s.show(ctx, st.ID, p)
	}
}

// nextFeed starts a new part of the running print: the filaments fed from one
// slot go on from another (or from a new spool in the same one).
func (s *Service) nextFeed(ctx context.Context, feeds []store.SpoolFeed, from, to string, progress float64, at time.Time) bool {
	r := refOf(to)
	for _, f := range feeds {
		if k := key(f.Unit, f.Slot, f.ExtID); from != to && k == to {
			return false // the print uses that slot for another filament
		}
	}
	done := false
	for _, f := range feeds {
		if key(f.Unit, f.Slot, f.ExtID) != from {
			continue
		}
		f.Seq++
		f.Unit, f.Slot, f.ExtID, f.Spool, f.FromPct, f.At = r.Unit, r.Slot, r.ExtID, "", max(progress, f.FromPct), at
		if to != from {
			if cur := s.slotSpool(to, f.JobID, ctx); cur != "" {
				f.Spool = cur
			}
		}
		if err := s.store.AddSpoolFeed(ctx, f); err != nil {
			s.log.Error("spools: next feed", "job", f.JobID, "err", err)
			continue
		}
		s.log.Info("print goes on from another spool", "job", f.JobID, "filament", f.Filament, "from", from, "to", to, "progress", progress)
		done = true
	}
	return done
}

// slotSpool is the spool known in a slot of the printer that runs a job.
func (s *Service) slotSpool(k string, jobID int64, ctx context.Context) string {
	j, err := s.store.JobUsageOf(ctx, jobID)
	if err != nil || j == nil {
		return ""
	}
	if p := s.printers[j.PrinterID]; p != nil && p.Slots[k] != nil {
		return p.Slots[k].Spool
	}
	return ""
}

// runout books the end of the spool that fed from slot k.
func (s *Service) runout(ctx context.Context, st printer.Status, p *printerState, k string, feeds func() []store.SpoolFeed,
	progress float64, now time.Time) {
	g := p.Gone[k]
	if g != nil && now.Sub(g.At) > tailTime {
		g = nil
	}
	if g == nil {
		cur := p.Slots[k]
		if cur == nil {
			return
		}
		g = &gone{stay: *cur, At: now, Fed: true}
		p.Gone[k] = g
	}
	g.Fed = true
	if g.Out {
		return
	}
	s.usedUp(ctx, st, k, g, now)
	s.ended(st.ID, p, k, g, now)
	// A new spool already in the slot feeds from now, not since it was put in.
	if cur := p.Slots[k]; cur != nil && cur.In && cur.Since.After(g.At) {
		for _, f := range feeds() {
			if key(f.Unit, f.Slot, f.ExtID) == k && f.Seq > 0 && !f.At.Before(cur.Since) {
				if err := s.store.MoveSpoolFeed(ctx, f, max(progress, f.FromPct)); err != nil {
					s.log.Error("spools: feed start", "job", f.JobID, "err", err)
				}
			}
		}
	}
}

// usedUp records a spool as used up, once.
func (s *Service) usedUp(ctx context.Context, st printer.Status, k string, g *gone, now time.Time) {
	if g.Out {
		return
	}
	g.Out = true
	r := refOf(k)
	x := &store.SpoolRunout{At: now, PrinterID: st.ID, Unit: r.Unit, Slot: r.Slot, Spool: g.Spool, Type: g.Type,
		Color: g.Color, CountedG: -1, StartG: -1, OverG: -1}
	if g.True != nil {
		x.Type, x.Color = g.True.Type, g.True.Color
		if x.Color == store.AnyColor {
			x.Color = ""
		}
	}
	if j, err := s.store.OpenJob(ctx, st.ID); err == nil && j != nil {
		x.JobID = j.ID
	}
	if g.Spool != "" {
		sp, err := s.store.SpoolByID(ctx, g.Spool)
		if err == nil && sp != nil {
			if !sp.EmptiedAt.IsZero() {
				return // written off before
			}
			s.compare(ctx, sp, x)
			sp.EmptiedAt = now
			if err := s.store.SaveSpool(ctx, sp); err != nil {
				s.log.Error("spools: used up", "spool", sp.UUID, "err", err)
			}
		}
	}
	if err := s.store.AddSpoolRunout(ctx, x); err != nil {
		s.log.Error("spools: runout", "err", err)
		return
	}
	s.log.Info("spool used up", "printer", st.ID, "slot", k, "spool", g.Spool, "type", g.Type, "color", g.Color,
		"counted_g", x.CountedG, "start_g", x.StartG)
}

// compare notes what was counted from a spool that ends, and from what.
func (s *Service) compare(ctx context.Context, sp *store.Spool, x *store.SpoolRunout) {
	if sp.StartG < 0 {
		return
	}
	if used, err := s.used(ctx, sp.UUID); err == nil {
		x.CountedG, x.StartG, x.StartSrc = used-sp.BaseG, sp.StartG, sp.StartSrc
	}
}

// measures tells whether an AMS measures what is left on a spool with a chip:
// the AMS Lite reports 100 % for any.
func measures(st printer.Status, unit int) bool {
	for _, a := range st.AMS {
		if a.ID == unit {
			return !strings.Contains(strings.ToLower(a.Name), "lite") && unit != 16
		}
	}
	return unit >= 0 && unit != 16
}

// read takes in what the printer read from the chip of the spool in a slot;
// true when something changed that is worth showing. s.mu is held.
func (s *Service) read(ctx context.Context, st printer.Status, t printer.Tray, cur *stay, watched bool, now time.Time) bool {
	fresh := cur.Spool != t.SpoolUUID
	sp, err := s.store.SpoolByID(ctx, t.SpoolUUID)
	if err != nil {
		s.log.Error("spools: read", "err", err)
		return false
	}
	save := false
	if sp == nil {
		sp = &store.Spool{UUID: t.SpoolUUID, StartG: -1, PrinterG: -1, CreatedAt: now}
		save = true
	}
	if fresh {
		s.leaveOthers(cur, sp.UUID)
		was := cur.Spool
		switch {
		case was != "" && !cur.Picked:
			// The chip changed with the slot never seen empty: a new spool.
			*cur = stay{Since: now, In: true, Type: cur.Type, Color: cur.Color}
		case watched || cur.Picked:
			s.name(ctx, st.ID, t.Unit, t.Slot, t.ExtID, cur.Since, was, sp.UUID)
		}
		cur.Spool, cur.Picked = sp.UUID, false
		if cur.True != nil && cur.True.Spool != sp.UUID {
			// The chip knows better than what was planned or said.
			cur.True = &Filament{Type: t.Type, Color: t.Color, Name: t.Brand, Spool: sp.UUID}
		}
		cur.Ask = false
		s.log.Info("spool read", "printer", st.ID, "slot", key(t.Unit, t.Slot, t.ExtID), "spool", sp.UUID, "type", t.Type, "color", t.Color)
	} else if cur.Picked {
		cur.Picked = false // the chip says so itself now
	}
	if fresh || sp.PrinterID != st.ID || sp.Unit != t.Unit || sp.Slot != t.Slot || sp.ExtID != t.ExtID {
		sp.PrinterID, sp.Unit, sp.Slot, sp.ExtID, sp.SeenAt = st.ID, t.Unit, t.Slot, t.ExtID, now
		save = true
	}
	set := func(dst *string, v string) {
		if v != "" && *dst != v {
			*dst, save = v, true
		}
	}
	set(&sp.Type, t.Type)
	set(&sp.Name, t.Brand)
	set(&sp.Color, t.Color)
	set(&sp.ProfileID, t.ProfileID)
	set(&sp.ProductID, t.ProductID)
	if t.WeightG > 0 && sp.WeightG != t.WeightG {
		sp.WeightG, save = t.WeightG, true
	}
	if sp.StartG < 0 && sp.WeightG > 0 {
		// Everything printed from it counts, also before the chip was read.
		sp.StartG, sp.StartSrc, sp.StartedAt, save = float64(sp.WeightG), store.SpoolFull, cur.Since, true
	}
	if measures(st, t.Unit) && t.RemainPct >= 0 && t.RemainG >= 0 && sp.PrinterG != t.RemainG {
		if sp.PrinterG < 0 && sp.StartSrc == store.SpoolFull {
			used, err := s.used(ctx, sp.UUID)
			if err == nil && sp.StartG-(used-sp.BaseG)-float64(t.RemainG) > usedBefore*sp.StartG {
				sp.StartSrc = store.SpoolGuess
			}
		}
		sp.PrinterG, sp.PrinterAt, save = t.RemainG, now, true
	}
	if save {
		if err := s.store.SaveSpool(ctx, sp); err != nil {
			s.log.Error("spools: save", "spool", sp.UUID, "err", err)
		}
	}
	return save || fresh
}

// start begins the count of a spool anew from an amount known now.
func (s *Service) start(ctx context.Context, sp *store.Spool, grams float64, src string, now time.Time) bool {
	used, err := s.used(ctx, sp.UUID)
	if err != nil {
		s.log.Error("spools: used", "spool", sp.UUID, "err", err)
		return false
	}
	sp.StartG, sp.StartSrc, sp.BaseG, sp.StartedAt = grams, src, used, now
	return true
}

// name books what was printed from a slot since then to a spool.
func (s *Service) name(ctx context.Context, printerID string, unit, slot, ext int, since time.Time, was, spool string) {
	n, err := s.store.NameSpoolFeeds(ctx, printerID, unit, slot, ext, since, was, spool)
	if err != nil {
		s.log.Error("spools: name feeds", "printer", printerID, "err", err)
	} else if n > 0 {
		s.log.Info("prints booked to a spool", "printer", printerID, "slot", key(unit, slot, ext), "spool", spool, "parts", n)
	}
}

// leaveOthers takes a spool out of any other slot it was thought to be in.
func (s *Service) leaveOthers(here *stay, uuid string) {
	for _, p := range s.printers {
		for _, c := range p.Slots {
			if c != here && c.Spool == uuid {
				c.Spool, c.Picked = "", false
			}
		}
	}
}

// used is what the farm's prints took from a spool so far, with the share of
// the print running now.
func (s *Service) used(ctx context.Context, uuid string) (float64, error) {
	uses, err := s.store.SpoolUses(ctx, uuid)
	if err != nil {
		return 0, err
	}
	var g float64
	for i := range uses {
		g += s.grams(&uses[i])
	}
	return g, nil
}

// grams is what a part of a print took, estimated while it runs.
func (s *Service) grams(u *store.SpoolUse) float64 {
	if u.Grams >= 0 {
		return u.Grams
	}
	if !u.Open {
		return 0
	}
	st, ok := s.hub.Get(u.PrinterID)
	if !ok || !inPrint(st.State) {
		return 0
	}
	to := float64(st.Progress)
	if st.ProgressExact > 0 {
		to = st.ProgressExact
	}
	if u.ToPct >= 0 {
		to = min(to, u.ToPct)
	}
	return u.EstG * max(to-u.FromPct, 0) / 100
}

func (s *Service) save(ctx context.Context) {
	b, _ := json.Marshal(s.printers)
	if err := s.store.SetSetting(ctx, stateKey, string(b)); err != nil {
		s.log.Error("spools: save slots", "err", err)
	}
}

// Refresh works out again what is left on the spools in the slots.
func (s *Service) Refresh(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, p := range s.printers {
		for k, c := range p.Slots {
			s.tell(ctx, id, k, c)
		}
		if p.Run != nil {
			if st, ok := s.hub.Get(id); ok {
				s.paint(id, p, st)
			}
		}
		if st, ok := s.hub.Get(id); ok && s.settleOld(id, p, st) {
			s.save(ctx)
		}
		s.show(ctx, id, p)
	}
}

// show gives the hub what is known of the spools in a printer. s.mu is held.
func (s *Service) show(ctx context.Context, id string, p *printerState) {
	out := map[hub.SlotRef]printer.SlotSpool{}
	k := -1.0
	for slot, c := range p.Slots {
		if !c.In || c.Spool == "" {
			if c.In && c.True != nil {
				var x printer.SlotSpool
				c.told(&x)
				out[refOf(slot)] = x
			}
			continue
		}
		sp, err := s.store.SpoolByID(ctx, c.Spool)
		if err != nil || sp == nil {
			continue
		}
		if k < 0 {
			f, err := s.factor(ctx)
			if err != nil {
				return
			}
			k = f.K
		}
		x := printer.SlotSpool{UUID: sp.UUID, Guess: sp.StartSrc == store.SpoolGuess, Picked: c.Picked, Empty: !sp.EmptiedAt.IsZero()}
		if used, err := s.used(ctx, sp.UUID); err == nil {
			x.LeftG = left(sp, used, k)
		}
		c.told(&x)
		out[refOf(slot)] = x
	}
	if same(p.shown, out) {
		return
	}
	p.shown = out
	s.hub.SetSpools(id, out)
}

func same(a, b map[hub.SlotRef]printer.SlotSpool) bool {
	if a == nil || len(a) != len(b) {
		return a == nil && len(b) == 0
	}
	for k, x := range a {
		y, ok := b[k]
		if !ok || x.UUID != y.UUID || x.Guess != y.Guess || x.Picked != y.Picked || x.Empty != y.Empty ||
			x.Told != y.Told || x.Type != y.Type || x.Color != y.Color || x.Name != y.Name ||
			(x.LeftG == nil) != (y.LeftG == nil) || (x.LeftG != nil && *x.LeftG != *y.LeftG) {
			return false
		}
	}
	return true
}

func left(sp *store.Spool, used, k float64) *int {
	g := 0
	switch {
	case !sp.EmptiedAt.IsZero():
	case sp.StartG < 0:
		return nil
	default:
		g = int(math.Round(max(sp.StartG-(used-sp.BaseG)*k, 0)))
	}
	return &g
}

// Factor is how much more the spools really gave than the farm counted,
// learned from the spools used up.
type Factor struct {
	// K multiplies the counted grams; 1 until enough spools were used up.
	K float64 `json:"k"`
	// Spools it was learned from, and how many it takes.
	Spools int `json:"spools"`
	Need   int `json:"need"`
}

func (s *Service) factor(ctx context.Context) (Factor, error) {
	list, err := s.store.SpoolRunouts(ctx)
	if err != nil {
		return Factor{K: 1}, err
	}
	return learn(list), nil
}

// learn takes the middle one of the spools that were followed from a known
// amount to the end. Counts far off are of spools the farm did not see all
// prints of.
func learn(list []store.SpoolRunout) Factor {
	f := Factor{K: 1, Need: minLearn}
	var ks []float64
	for _, r := range list {
		if r.CountedG <= 0 || r.StartG < minStart || (r.StartSrc != store.SpoolFull && r.StartSrc != store.SpoolPerson) {
			continue
		}
		over := 0.0
		if r.ByPerson {
			if r.OverG < 0 {
				continue // nobody said how much was left
			}
			over = r.OverG
		}
		if k := (r.StartG - over) / r.CountedG; k >= learnLow && k <= learnTop {
			ks = append(ks, k)
		}
	}
	f.Spools = len(ks)
	if len(ks) < minLearn {
		return f
	}
	sort.Float64s(ks)
	n := len(ks)
	f.K = (ks[(n-1)/2] + ks[n/2]) / 2
	return f
}

// Errors of the calls below.
var (
	ErrNoSpool = errors.New("the farm does not know this spool")
	ErrNoSlot  = errors.New("no such slot")
	ErrEmpty   = errors.New("the slot is empty")
	ErrChip    = errors.New("the printer read the chip of this spool: it is known")
	ErrInUse   = errors.New("this spool is in another slot")
	ErrBad     = errors.New("nothing to change")
)

// Pick says which known spool is in a slot whose printer does not read its
// chip; "" takes it back. What was printed from the slot since the spool was
// put in is booked to it.
func (s *Service) Pick(ctx context.Context, printerID string, unit, slot, ext int, uuid string) error {
	st, ok := s.hub.Get(printerID)
	if !ok {
		return ErrNoSlot
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.printers[printerID]
	if p == nil || p.Slots[key(unit, slot, ext)] == nil {
		return ErrNoSlot
	}
	cur := p.Slots[key(unit, slot, ext)]
	if !cur.In {
		return ErrEmpty
	}
	for _, t := range st.Trays {
		if t.Unit == unit && t.Slot == slot && t.ExtID == ext && t.SpoolUUID != "" {
			return ErrChip
		}
	}
	if uuid == cur.Spool {
		return nil
	}
	if uuid != "" {
		sp, err := s.store.SpoolByID(ctx, uuid)
		if err != nil {
			return err
		}
		if sp == nil {
			return ErrNoSpool
		}
		for _, o := range s.printers {
			for _, c := range o.Slots {
				if c != cur && c.In && c.Spool == uuid {
					return ErrInUse
				}
			}
		}
		sp.PrinterID, sp.Unit, sp.Slot, sp.ExtID, sp.SeenAt = printerID, unit, slot, ext, s.now()
		if err := s.store.SaveSpool(ctx, sp); err != nil {
			return err
		}
	}
	s.name(ctx, printerID, unit, slot, ext, cur.Since, cur.Spool, uuid)
	cur.Spool, cur.Picked = uuid, uuid != ""
	s.log.Info("spool picked", "printer", printerID, "slot", key(unit, slot, ext), "spool", uuid)
	s.save(ctx)
	s.show(ctx, printerID, p)
	return nil
}

// Change is what a person says of a spool; nil = as it is.
type Change struct {
	LeftG *float64 `json:"left_g"` // weighed or guessed: the count starts anew from it
	Note  *string  `json:"note"`
	// Empty: true = it is used up, false = it is not (or it was refilled:
	// give LeftG with it).
	Empty *bool `json:"empty"`
	// OverG is what was left on a spool written off (with Empty true).
	OverG *float64 `json:"over_g"`
	// New: it was new when first seen, whatever the AMS measured.
	New bool `json:"new"`
}

func badGrams(g *float64) bool { return g != nil && (*g < 0 || *g > 20000 || math.IsNaN(*g)) }

// Edit corrects a spool.
func (s *Service) Edit(ctx context.Context, uuid string, c Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, err := s.store.SpoolByID(ctx, uuid)
	if err != nil {
		return err
	}
	if sp == nil {
		return ErrNoSpool
	}
	if c.LeftG == nil && c.Note == nil && c.Empty == nil && !c.New || badGrams(c.LeftG) || badGrams(c.OverG) {
		return ErrBad
	}
	now := s.now()
	if c.Note != nil {
		sp.Note = strings.TrimSpace(*c.Note)
	}
	switch {
	case c.LeftG != nil:
		if !s.start(ctx, sp, *c.LeftG, store.SpoolPerson, now) {
			return errors.New("the count could not be read")
		}
		sp.EmptiedAt = time.Time{}
	case c.Empty != nil && *c.Empty && sp.EmptiedAt.IsZero():
		x := &store.SpoolRunout{At: now, PrinterID: sp.PrinterID, Unit: sp.Unit, Slot: sp.Slot, Spool: uuid, Type: sp.Type,
			Color: sp.Color, CountedG: -1, StartG: -1, ByPerson: true, OverG: -1}
		if c.OverG != nil {
			x.OverG = *c.OverG
		}
		s.compare(ctx, sp, x)
		if err := s.store.AddSpoolRunout(ctx, x); err != nil {
			return err
		}
		sp.EmptiedAt = now
	case c.New && sp.StartSrc == store.SpoolGuess:
		sp.StartSrc = store.SpoolFull
	case c.Empty != nil && !*c.Empty && !sp.EmptiedAt.IsZero():
		// It had not run out: the comparison made then was wrong.
		list, err := s.store.SpoolRunouts(ctx)
		if err != nil {
			return err
		}
		for _, r := range list {
			if r.Spool == uuid && r.At.Equal(sp.EmptiedAt) {
				if err := s.store.DeleteSpoolRunout(ctx, r.ID); err != nil {
					return err
				}
			}
		}
		sp.EmptiedAt = time.Time{}
	}
	if err := s.store.SaveSpool(ctx, sp); err != nil {
		return err
	}
	s.log.Info("spool changed by a person", "spool", uuid, "start_g", sp.StartG, "empty", !sp.EmptiedAt.IsZero())
	for id, p := range s.printers {
		s.show(ctx, id, p)
	}
	return nil
}

// Info is a spool as the pages show it.
type Info struct {
	store.Spool
	LeftG *int `json:"left_g"`
	// UsedG is what all prints of the farm took from it, Prints how many.
	UsedG  float64 `json:"used_g"`
	Prints int     `json:"prints"`
	// Here: it is in the slot named by printer_id, unit and slot now.
	Here   bool `json:"here"`
	Picked bool `json:"picked"`
	// Runout is the comparison made when it ended last.
	Runout *store.SpoolRunout `json:"runout,omitempty"`
}

// List is all of it.
type List struct {
	Spools  []Info              `json:"spools"`
	Factor  Factor              `json:"factor"`
	Runouts []store.SpoolRunout `json:"runouts"`
}

// List lists the known spools, those in printers first, then by when they
// were seen last; used up ones at the end.
func (s *Service) List(ctx context.Context) (*List, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spools, err := s.store.Spools(ctx)
	if err != nil {
		return nil, err
	}
	runouts, err := s.store.SpoolRunouts(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := s.store.SpoolUses(ctx, "")
	if err != nil {
		return nil, err
	}
	used := map[string]float64{}
	jobs := map[string]map[int64]bool{}
	for i := range uses {
		u := &uses[i]
		used[u.Spool] += s.grams(u)
		if jobs[u.Spool] == nil {
			jobs[u.Spool] = map[int64]bool{}
		}
		jobs[u.Spool][u.JobID] = true
	}
	here := map[string]*stay{}
	for _, p := range s.printers {
		for _, c := range p.Slots {
			if c.In && c.Spool != "" {
				here[c.Spool] = c
			}
		}
	}
	out := &List{Spools: []Info{}, Factor: learn(runouts), Runouts: runouts}
	for i := range spools {
		x := Info{Spool: spools[i], UsedG: used[spools[i].UUID], Prints: len(jobs[spools[i].UUID])}
		x.LeftG = left(&spools[i], x.UsedG, out.Factor.K)
		if c := here[x.UUID]; c != nil {
			x.Here, x.Picked = true, c.Picked
		}
		for j := range runouts {
			if runouts[j].Spool == x.UUID {
				x.Runout = &runouts[j]
				break
			}
		}
		out.Spools = append(out.Spools, x)
	}
	rank := func(x *Info) int {
		switch {
		case x.Here:
			return 0
		case x.EmptiedAt.IsZero():
			return 1
		}
		return 2
	}
	sort.SliceStable(out.Spools, func(i, j int) bool {
		a, b := &out.Spools[i], &out.Spools[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		return a.SeenAt.After(b.SeenAt)
	})
	return out, nil
}

// Uses lists the prints made from a spool, newest first.
func (s *Service) Uses(ctx context.Context, uuid string) ([]store.SpoolUse, error) {
	uses, err := s.store.SpoolUses(ctx, uuid)
	for i := range uses {
		uses[i].Grams = s.grams(&uses[i])
	}
	return uses, err
}

// seed makes the spools of the prints recorded before the farm counted by
// spool, from the last amount an AMS measured on each.
func (s *Service) seed(ctx context.Context) error {
	if v, err := s.store.Setting(ctx, seededKey); err != nil || v != "" {
		return err
	}
	list, err := s.store.ChipHistories(ctx)
	if err != nil {
		return err
	}
	spools := map[string]*store.Spool{}
	used := map[string]float64{}
	var order []string
	for _, h := range list {
		sp := spools[h.Spool]
		if sp == nil {
			sp = &store.Spool{UUID: h.Spool, StartG: -1, PrinterG: -1, CreatedAt: h.Start}
			spools[h.Spool] = sp
			order = append(order, h.Spool)
		}
		for _, f := range []struct {
			dst *string
			v   string
		}{{&sp.Type, h.Type}, {&sp.Name, h.Name}, {&sp.Color, strings.TrimPrefix(h.Color, "#")}, {&sp.ProfileID, h.ProfileID}, {&sp.ProductID, h.ProductID}} {
			if f.v != "" {
				*f.dst = f.v
			}
		}
		sp.PrinterID, sp.Unit, sp.Slot, sp.ExtID, sp.SeenAt = h.PrinterID, h.Unit, h.Slot, h.ExtID, h.Start
		measured := func(g, pct int, at time.Time) {
			if g < 0 || pct < 0 || h.Unit == 16 {
				return
			}
			if pct >= 10 && pct < 100 && sp.WeightG == 0 || pct == 100 {
				sp.WeightG = int(math.Round(float64(g)*100/float64(pct)/50) * 50)
			}
			sp.StartG, sp.StartSrc, sp.StartedAt, sp.BaseG = float64(g), store.SpoolPrinter, at, used[h.Spool]
			sp.PrinterG, sp.PrinterAt = g, at
			if pct == 100 {
				sp.StartSrc = store.SpoolFull
			}
		}
		measured(h.StartG, h.StartPct, h.Start)
		used[h.Spool] += max(h.UsedG, 0)
		if !h.End.IsZero() {
			measured(h.EndG, h.EndPct, h.End)
		}
	}
	for _, u := range order {
		if err := s.store.SaveSpool(ctx, spools[u]); err != nil {
			return err
		}
	}
	s.log.Info("spools: made from earlier prints", "spools", len(order))
	return s.store.SetSetting(ctx, seededKey, "1")
}
