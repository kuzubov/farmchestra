package spools

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/operator"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Leftovers mode: the ends of several spools go into one print. A printer goes
// on by itself only with a slot of the same preset and colour, so the farm
// tells it one made-up colour for all of them (a slot with a chip takes it
// too) and keeps in mind what each spool really is. During a print the AMS
// reads no chips, so spools put in then are taken in the order planned.
//
// When a spool ends the AMS goes on with the lowest slot that holds one. To
// keep the order, an emptied slot is filled only when every spool still
// waiting is in a lower slot.

// Filament is what a spool really is.
type Filament struct {
	Type  string `json:"type"`
	Color string `json:"color"` // RRGGBB, or "-": a leftover nobody cares about
	Name  string `json:"name"`
	Spool string `json:"spool,omitempty"` // its chip, when known
}

// Leftovers is the mode on one printer.
type Leftovers struct {
	StartedAt time.Time `json:"started_at"`
	// What the printer is told of every slot.
	Type      string `json:"type"`
	Color     string `json:"color"`
	ProfileID string `json:"profile_id"`
	// Slots taking part, in the order of the AMS.
	Slots []string `json:"slots"`
	// Next are the spools to put in when slots get empty.
	Next []Filament `json:"next"`
	// Kept are spools already named for slots still empty, after one for a
	// later slot was put in first. They hold until the printer goes on from
	// another slot.
	Kept map[string]Filament `json:"kept,omitempty"`
	// Ending: finished by a person; the slots get their own colours back when
	// the printer is free.
	Ending bool `json:"ending,omitempty"`

	problems map[string]string
	tried    map[string]time.Time
	setting  bool
	real     map[string]bool // told what is really in them, at the end
}

func (r *Leftovers) has(k string) bool {
	if r == nil {
		return false
	}
	for _, s := range r.Slots {
		if s == k {
			return true
		}
	}
	return false
}

// Slots tells printers what is in their slots.
type Slots interface {
	SetSlotAs(ctx context.Context, printerID string, unit, slot int, profileID, typ, color string) error
	ReadSlot(ctx context.Context, printerID string, unit, slot int) error
	// ClearSlot has the printer forget what it says of a slot with a spool.
	ClearSlot(ctx context.Context, printerID string, unit, slot int) error
	// ChipsPending: chips are being read there or still to read.
	ChipsPending(printerID string) bool
	// SlotsBusy: the farm is sending a print or reading something there.
	SlotsBusy(printerID string) bool
}

// UseSlots enables the leftovers mode.
func (s *Service) UseSlots(x Slots) { s.slots = x }

const (
	setAgain = 30 * time.Second
	// readTime: an AMS reads the chip of a spool put in while the printer is
	// free; before that is over the slot is not described anew.
	readTime = 45 * time.Second
)

// Errors of the leftovers mode.
var (
	ErrNoRun    = errors.New("leftovers mode is not on at this printer")
	ErrRunOn    = errors.New("leftovers mode is on at this printer already")
	ErrPrinting = errors.New("the printer is printing: slots can be described only when it is free")
	ErrFilament = errors.New("say the material and the colour of every spool; all of one material")
	ErrSides    = errors.New("the slots must feed the same nozzle")
	ErrOff      = errors.New("the printer is offline")
)

var hexColor = regexp.MustCompile(`^[0-9A-F]{6}(80)?$`)

func (f *Filament) clean(typ string) bool {
	f.Type = strings.TrimSpace(f.Type)
	f.Name = strings.TrimSpace(f.Name)
	if f.Color = strings.TrimSpace(f.Color); f.Color != store.AnyColor {
		f.Color = colorlab.Code(f.Color)
	}
	return strings.EqualFold(f.Type, typ) && typ != "" && (f.Color == store.AnyColor || hexColor.MatchString(f.Color))
}

// SlotContent is what a person says is in a slot.
type SlotContent struct {
	Unit     int       `json:"unit"`
	Slot     int       `json:"slot"`
	Filament *Filament `json:"filament"` // nil: empty, or the chip says it
}

// StartLeftovers turns the mode on. Slots with a spool the farm knows by its
// chip need no filament.
func (s *Service) StartLeftovers(ctx context.Context, id, typ, color, profile string, slots []SlotContent, next []Filament) error {
	st, ok := s.hub.Get(id)
	switch {
	case !ok || s.slots == nil:
		return ErrNoSlot
	case !st.Online:
		return ErrOff
	case operator.Busy(st):
		return ErrPrinting
	}
	color = strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(color), "#"))
	typ = strings.TrimSpace(typ)
	if typ == "" || !hexColor.MatchString(color) || len(slots) == 0 {
		return ErrFilament
	}
	for i := range next {
		if !next[i].clean(typ) {
			return ErrFilament
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.printers[id]
	if p == nil {
		return ErrNoSlot
	}
	if p.Run != nil {
		return ErrRunOn
	}
	now := s.now()
	run := &Leftovers{StartedAt: now, Type: typ, Color: color, ProfileID: profile, Next: append([]Filament{}, next...)}
	truth := map[*stay]*Filament{}
	side, spools := -2, map[string]bool{}
	for _, c := range slots {
		k := key(c.Unit, c.Slot, 0)
		cur := p.Slots[k]
		if cur == nil || c.Unit < 0 || run.has(k) {
			return ErrNoSlot
		}
		for _, t := range st.Trays {
			if key(t.Unit, t.Slot, t.ExtID) == k {
				if side != -2 && side != t.Extruder {
					return ErrSides
				}
				side = t.Extruder
			}
		}
		run.Slots = append(run.Slots, k)
		if !cur.In {
			continue
		}
		f := c.Filament
		if cur.Spool != "" && !cur.Picked {
			f = s.ofSpool(ctx, cur.Spool)
		}
		if f == nil || !f.clean(typ) {
			return ErrFilament
		}
		if f.Spool != "" && f.Spool != cur.Spool && (spools[f.Spool] || s.elsewhere(f.Spool, cur)) {
			return ErrInUse
		}
		spools[f.Spool] = true
		truth[cur] = f
	}
	sort.Slice(run.Slots, func(i, j int) bool { return before(run.Slots[i], run.Slots[j]) })
	p.Run = run
	for _, k := range run.Slots {
		if f := truth[p.Slots[k]]; f != nil {
			s.tellStay(ctx, id, k, p.Slots[k], f, now)
		}
	}
	s.log.Info("leftovers mode on", "printer", id, "slots", run.Slots, "color", color, "next", len(next))
	s.save(ctx)
	s.show(ctx, id, p)
	s.paint(id, p, st)
	return nil
}

func before(a, b string) bool {
	x, y := refOf(a), refOf(b)
	if x.Unit != y.Unit {
		return x.Unit < y.Unit
	}
	return x.Slot < y.Slot
}

func (s *Service) ofSpool(ctx context.Context, uuid string) *Filament {
	sp, err := s.store.SpoolByID(ctx, uuid)
	if err != nil || sp == nil {
		return nil
	}
	name := sp.Name
	if name == "" {
		name = sp.Type
	}
	return &Filament{Type: sp.Type, Color: sp.Color, Name: name, Spool: uuid}
}

func (s *Service) elsewhere(uuid string, here *stay) bool {
	for _, p := range s.printers {
		for _, c := range p.Slots {
			if c != here && c.In && c.Spool == uuid {
				return true
			}
		}
	}
	return false
}

// tellStay notes what is really in a slot, for the prints since a time. s.mu
// is held.
func (s *Service) tellStay(ctx context.Context, id, k string, c *stay, f *Filament, from time.Time) {
	c.Ask = false
	c.True, c.TrueFrom = f, from
	if f.Spool != c.Spool {
		r := refOf(k)
		s.name(ctx, id, r.Unit, r.Slot, r.ExtID, from, c.Spool, f.Spool)
		if f.Spool != "" {
			s.leaveOthers(c, f.Spool)
		}
		c.Spool, c.Picked = f.Spool, f.Spool != ""
	}
	s.tell(ctx, id, k, c)
}

// tell books the prints from a slot to what is really in it. s.mu is held.
func (s *Service) tell(ctx context.Context, id, k string, c *stay) {
	if c.True == nil || !c.In {
		return
	}
	r := refOf(k)
	if err := s.store.TellSpoolFeeds(ctx, id, r.Unit, r.Slot, r.ExtID, c.TrueFrom, c.True.Type, c.True.Color); err != nil {
		s.log.Error("leftovers: feeds", "printer", id, "err", err)
	}
	if c.Spool != "" {
		s.name(ctx, id, r.Unit, r.Slot, r.ExtID, c.TrueFrom, "", c.Spool)
	}
}

// targets says which spool of the plan goes into which empty slot now, and
// which empty slots have to wait to keep the order.
func (r *Leftovers) targets(p *printerState, printing bool) map[string]int {
	top := -1
	for i, k := range r.Slots {
		if c := p.Slots[k]; c != nil && c.In && printing && k != p.Active {
			top = i
		}
	}
	out := map[string]int{}
	n := 0
	for i, k := range r.Slots {
		if c := p.Slots[k]; c == nil || c.In || i < top {
			continue
		}
		if _, ok := r.Kept[k]; ok {
			continue
		}
		out[k] = n // may be past the end of the plan: nothing to put in
		n++
	}
	return out
}

// take takes the spool planned for an empty slot out of the plan; nil when
// there is none. Call it before the slot counts as filled.
func (r *Leftovers) take(p *printerState, k string, printing bool) *Filament {
	if f, ok := r.Kept[k]; ok {
		delete(r.Kept, k)
		return &f
	}
	to := r.targets(p, printing)
	i, ok := to[k]
	if !ok || i >= len(r.Next) {
		return nil
	}
	f := r.Next[i]
	rest := append([]Filament{}, r.Next[i+1:]...)
	if !printing {
		r.Next = append(append([]Filament{}, r.Next[:i]...), rest...)
		return &f
	}
	for other, n := range to {
		if n < i {
			if r.Kept == nil {
				r.Kept = map[string]Filament{}
			}
			r.Kept[other] = r.Next[n]
		}
	}
	r.Next = rest
	return &f
}

// release puts the spools kept for slots back at the start of the plan: the
// printer went on, their turn may be over.
func (r *Leftovers) release() {
	if r == nil || len(r.Kept) == 0 {
		return
	}
	var l []Filament
	for _, k := range r.Slots {
		if f, ok := r.Kept[k]; ok {
			l = append(l, f)
		}
	}
	r.Next, r.Kept = append(l, r.Next...), nil
}

// putIn notes a spool put into a slot of the mode; plan is the one that was to
// go there. s.mu is held.
func (s *Service) putIn(ctx context.Context, id string, p *printerState, k string, plan *Filament) {
	c := p.Slots[k]
	if f := plan; f != nil {
		s.tellStay(ctx, id, k, c, f, c.Since)
		s.log.Info("leftovers: spool put in as planned", "printer", id, "slot", k, "filament", f.Name, "color", f.Color, "spool", f.Spool)
		return
	}
	c.Ask = true
	s.log.Info("leftovers: spool put in, not in the plan", "printer", id, "slot", k)
}

// ChangeLeftovers replaces the plan (next, nil = as it is) or corrects what is
// in a slot (nil = as it is).
func (s *Service) ChangeLeftovers(ctx context.Context, id string, next *[]Filament, in *SlotContent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.printers[id]
	if p == nil || p.Run == nil {
		return ErrNoRun
	}
	if next != nil {
		l := append([]Filament{}, *next...)
		for i := range l {
			if !l[i].clean(p.Run.Type) {
				return ErrFilament
			}
		}
		p.Run.Next = l
	}
	if in != nil {
		k := key(in.Unit, in.Slot, 0)
		c := p.Slots[k]
		switch {
		case !p.Run.has(k) || c == nil:
			return ErrNoSlot
		case !c.In:
			return ErrEmpty
		case in.Filament == nil || !in.Filament.clean(p.Run.Type):
			return ErrFilament
		case in.Filament.Spool != "" && s.elsewhere(in.Filament.Spool, c):
			return ErrInUse
		}
		from := c.TrueFrom
		if from.IsZero() {
			from = c.Since
		}
		s.tellStay(ctx, id, k, c, in.Filament, from)
	}
	s.save(ctx)
	s.show(ctx, id, p)
	return nil
}

// EndLeftovers turns the mode off: the slots get back what is really in them,
// as soon as the printer is free.
func (s *Service) EndLeftovers(ctx context.Context, id string) error {
	st, _ := s.hub.Get(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.printers[id]
	if p == nil || p.Run == nil {
		return ErrNoRun
	}
	p.Run.Ending = true
	p.Run.tried = nil
	s.save(ctx)
	s.paint(id, p, st)
	return nil
}

// LeftoversOn tells whether a slot belongs to the leftovers mode; slot -1:
// whether the mode is on at the printer.
func (s *Service) LeftoversOn(id string, unit, slot int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.printers[id]
	return p != nil && p.Run != nil && (slot < 0 || p.Run.has(key(unit, slot, 0)))
}

type job struct {
	k                   string
	unit, slot          int
	profile, typ, color string
	read                bool // then have the chip read
	forget              bool // the printer then knows what is in the slot
}

// paint tells the printer what it is to believe of the slots: the made-up
// colour, or at the end of the mode what is really in them. s.mu is held; the
// printer is told in the background.
func (s *Service) paint(id string, p *printerState, st printer.Status) {
	run := p.Run
	if run == nil || run.setting || s.slots == nil || !st.Online || operator.Busy(st) || s.slots.SlotsBusy(id) {
		return
	}
	now := s.now()
	if run.tried == nil {
		run.tried = map[string]time.Time{}
	}
	if run.problems == nil {
		run.problems = map[string]string{}
	}
	ctx := context.Background()
	var jobs []job
	waiting := false
	for _, t := range st.Trays {
		k := key(t.Unit, t.Slot, t.ExtID)
		c := p.Slots[k]
		if !run.has(k) || c == nil || !c.In || t.Empty {
			continue
		}
		if t.Reading || t.SpoolUUID == "" && c.Since.After(run.StartedAt) && now.Sub(c.Since) < readTime {
			waiting = true
			continue
		}
		if c.True == nil && c.Spool != "" {
			if f := s.ofSpool(ctx, c.Spool); f != nil {
				s.tellStay(ctx, id, k, c, f, c.Since)
			}
		}
		j := job{k: k, unit: t.Unit, slot: t.Slot, profile: run.ProfileID, typ: run.Type, color: run.Color}
		if run.Ending {
			if c.True == nil || c.True.Color == store.AnyColor {
				continue // nobody said what it is
			}
			j.color, j.forget = c.True.Color, true
			if c.Spool != "" {
				j.read = true
				if sp, err := s.store.SpoolByID(ctx, c.Spool); err == nil && sp != nil && sp.ProfileID != "" && st.Brand == "bambu" {
					j.profile = sp.ProfileID
				}
			}
		}
		if t.SpoolUUID == "" && !t.Unidentified && strings.EqualFold(t.Type, j.typ) && t.Color == j.color && (j.profile == "" || t.ProfileID == j.profile) {
			delete(run.problems, k)
			if !j.forget {
				continue
			}
		} else if last, ok := run.tried[k]; ok && now.Sub(last) < setAgain {
			waiting = true
			continue
		}
		run.tried[k] = now
		jobs = append(jobs, j)
	}
	if len(jobs) == 0 {
		if run.Ending && !waiting {
			p.Run = nil
			s.forgetFake(ctx, id, p, run)
			s.log.Info("leftovers mode off", "printer", id)
			s.save(ctx)
			s.show(ctx, id, p)
		}
		return
	}
	run.setting = true
	go s.tellPrinter(id, p, run, jobs)
}

func (s *Service) tellPrinter(id string, p *printerState, run *Leftovers, jobs []job) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	for _, j := range jobs {
		err := s.slots.SetSlotAs(ctx, id, j.unit, j.slot, j.profile, j.typ, j.color)
		if errors.Is(err, printer.ErrNoAck) {
			err = nil // the report shows whether it took it
		}
		s.log.Info("leftovers: slot described", "printer", id, "slot", j.k, "color", j.color, "err", err)
		if err == nil {
			s.hub.MarkSlotNamed(id, j.unit, j.slot, 0)
			if j.read {
				if err := s.slots.ReadSlot(ctx, id, j.unit, j.slot); err != nil {
					s.log.Info("leftovers: chip not read again", "printer", id, "slot", j.k, "err", err)
				}
			}
		}
		s.mu.Lock()
		if err != nil {
			run.problems[j.k] = err.Error()
		} else {
			delete(run.problems, j.k)
			if j.forget {
				if run.real == nil {
					run.real = map[string]bool{}
				}
				run.real[j.k] = true
			}
			if c := p.Slots[j.k]; j.forget && c != nil && c.In {
				c.True = nil
				// Still known after a restart, when the chip was not read again.
				c.Picked = c.Spool != ""
			}
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	run.setting = false
	if run.Ending && p.Run == run && len(run.problems) == 0 {
		p.Run = nil
		s.forgetFake(ctx, id, p, run)
		s.log.Info("leftovers mode off", "printer", id)
	}
	s.save(ctx)
	s.show(ctx, id, p)
	s.mu.Unlock()
}

// SlotView is a slot of the mode as the pages show it.
type SlotView struct {
	Unit     int    `json:"unit"`
	Slot     int    `json:"slot"`
	SlotName string `json:"slot_name"`
	// State: feeding, waiting (its turn comes), empty.
	State    string    `json:"state"`
	Filament *Filament `json:"filament,omitempty"` // what is really in it
	Ask      bool      `json:"ask,omitempty"`      // a person has to say it
	Ready    bool      `json:"ready"`              // the printer believes the made-up colour
	Problem  string    `json:"problem,omitempty"`
	// Put is the spool to put in now; Hold: leave it empty for now, a spool
	// put in here would come before those waiting.
	Put  *Filament `json:"put,omitempty"`
	Hold bool      `json:"hold,omitempty"`
}

// View is the mode on one printer as the pages show it.
type View struct {
	PrinterID string     `json:"printer_id"`
	StartedAt time.Time  `json:"started_at"`
	Type      string     `json:"type"`
	Color     string     `json:"color"`
	Ending    bool       `json:"ending"`
	Printing  bool       `json:"printing"`
	Slots     []SlotView `json:"slots"`
	Next      []Filament `json:"next"`
	// Linked: the printer goes on from one of the spools to the next by
	// itself; false with two or more spools: it said it will not.
	Linked bool `json:"linked"`
}

// Leftovers lists the printers in the mode.
func (s *Service) Leftovers() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []View{}
	for id, p := range s.printers {
		if p.Run == nil {
			continue
		}
		st, _ := s.hub.Get(id)
		out = append(out, view(id, p, st))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

func view(id string, p *printerState, st printer.Status) View {
	r := p.Run
	printing := inPrint(st.State)
	v := View{PrinterID: id, StartedAt: r.StartedAt, Type: r.Type, Color: r.Color, Ending: r.Ending, Printing: printing,
		Slots: []SlotView{}, Next: append([]Filament{}, r.Next...), Linked: true}
	trays := map[string]printer.Tray{}
	for _, t := range st.Trays {
		trays[key(t.Unit, t.Slot, t.ExtID)] = t
	}
	put := r.targets(p, printing)
	link := -1
	for _, k := range r.Slots {
		ref, c, t := refOf(k), p.Slots[k], trays[k]
		x := SlotView{Unit: ref.Unit, Slot: ref.Slot, State: "empty", Problem: r.problems[k]}
		x.SlotName = printer.SlotName(st, printer.Tray{Unit: ref.Unit, Slot: ref.Slot})
		if c != nil && c.In {
			x.State, x.Filament, x.Ask = "waiting", c.True, c.Ask
			if printing && p.Active == k {
				x.State = "feeding"
			}
			// During a print the AMS does not say what a spool put in is.
			x.Ready = printing || !t.Unidentified && t.SpoolUUID == "" && strings.EqualFold(t.Type, r.Type) && t.Color == r.Color
			if link >= 0 && (t.Linked == 0 || t.Linked != link) {
				v.Linked = false
			}
			link = t.Linked
		} else if printing && p.Active == k {
			x.State = "feeding" // its tail
		}
		if c != nil && !c.In && !r.Ending {
			if f, ok := r.Kept[k]; ok {
				x.Put = &f
			} else if i, ok := put[k]; !ok {
				x.Hold = true
			} else if i < len(r.Next) {
				f := r.Next[i]
				x.Put = &f
			}
		}
		v.Slots = append(v.Slots, x)
	}
	return v
}

// told is what the farm knows better than the printer of a slot.
func (c *stay) told(x *printer.SlotSpool) {
	if c.True == nil {
		return
	}
	x.Told, x.Type, x.Name = true, c.True.Type, c.True.Name
	if x.Color = c.True.Color; x.Color == store.AnyColor {
		x.Color = ""
	}
}
