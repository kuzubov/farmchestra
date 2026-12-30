// Package manage is the owner's side of the farm: what was bought (filament,
// nozzles, build plates, other consumables), the filament left on the shelf
// and reports on the work done.
package manage

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/store"
)

// ErrInput is a request a person has to correct.
var ErrInput = errors.New("invalid input")

// Colours of one material closer than sameColor (delta E) are one stock
// line; a print's filament goes to the nearest line of its material up to
// useColor (a spool's reported colour is often a bit off the maker's).
const (
	sameColor = 10.0
	useColor  = 25.0

	// A pale pink is as near to white as a dark grey is to black, but nobody
	// calls it white: beyond sameColor a filament without a colour of its own
	// (chroma up to neutral) and a coloured one (from tinted) do not match.
	neutral = 9.0
	tinted  = 13.0
	// Two coloured ones match only with about the same hue (degrees): pale
	// pink is no beige either.
	sameHue = 30.0
)

// useDistance is how far the filament a print used is from a stock line, and
// whether it may be of that line.
func useDistance(line, used string) (float64, bool) {
	d := colorlab.Distance(line, used)
	if d <= sameColor {
		return d, true
	}
	if d > useColor {
		return d, false
	}
	a, b := colorlab.Chroma(line), colorlab.Chroma(used)
	if min(a, b) <= neutral {
		return d, max(a, b) < tinted
	}
	return d, colorlab.HueApart(line, used) <= sameHue
}

// Manager keeps the purchases and works out stock and reports.
type Manager struct {
	store *store.Store
	now   func() time.Time
}

// New creates the manager.
func New(st *store.Store) *Manager { return &Manager{store: st, now: time.Now} }

// Material is the base material of a name: "PLA Matte" and "pla" are PLA.
func Material(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if i := strings.IndexAny(s, " _"); i > 0 {
		s = s[:i]
	}
	return s
}

var kinds = map[string]bool{store.ItemFilament: true, store.ItemNozzle: true, store.ItemPlate: true, store.ItemPart: true, store.ItemOther: true}

// SavePurchase checks and saves an order (new when its ID is 0).
func (m *Manager) SavePurchase(ctx context.Context, p *store.Purchase) error {
	trim := func(s *string) { *s = strings.TrimSpace(*s) }
	trim(&p.BoughtOn)
	trim(&p.Shop)
	trim(&p.URL)
	trim(&p.Currency)
	trim(&p.Note)
	if _, err := time.Parse(time.DateOnly, p.BoughtOn); err != nil {
		return fmt.Errorf("%w: the date is YYYY-MM-DD", ErrInput)
	}
	p.Currency = strings.ToUpper(p.Currency)
	if p.Price < 0 {
		return fmt.Errorf("%w: the price cannot be below 0", ErrInput)
	}
	if len(p.Items) == 0 {
		return fmt.Errorf("%w: the order has no items", ErrInput)
	}
	for i := range p.Items {
		it := &p.Items[i]
		for _, s := range []*string{&it.Kind, &it.Brand, &it.Product, &it.Material, &it.ColorName, &it.Size, &it.PrinterModel, &it.Note} {
			trim(s)
		}
		n := i + 1
		if !kinds[it.Kind] {
			return fmt.Errorf("%w: item %d: the kind is filament, nozzle, plate, part or other", ErrInput, n)
		}
		if it.Qty < 1 || it.Qty > 100000 {
			return fmt.Errorf("%w: item %d: the quantity is 1 or more", ErrInput, n)
		}
		if it.Price < 0 || it.UnitG < 0 {
			return fmt.Errorf("%w: item %d: price and weight cannot be below 0", ErrInput, n)
		}
		if it.Kind != store.ItemFilament {
			it.Material, it.Color, it.ColorName, it.UnitG = "", "", "", 0
			continue
		}
		it.Material = Material(it.Material)
		if it.Material == "" {
			return fmt.Errorf("%w: item %d: the filament needs its material (PLA, PETG, ...)", ErrInput, n)
		}
		if it.Color = colorlab.Hex(it.Color); it.Color == "" {
			return fmt.Errorf("%w: item %d: the filament needs its colour", ErrInput, n)
		}
		if it.UnitG == 0 {
			return fmt.Errorf("%w: item %d: the filament needs the weight of a spool", ErrInput, n)
		}
	}
	return m.store.SavePurchase(ctx, p)
}

// Purchases lists the orders, newest first.
func (m *Manager) Purchases(ctx context.Context) ([]store.Purchase, error) {
	return m.store.Purchases(ctx)
}

// DeletePurchase removes an order.
func (m *Manager) DeletePurchase(ctx context.Context, id int64) error {
	return m.store.DeletePurchase(ctx, id)
}

// AddCount records how much filament of a material and colour is on the
// shelf now.
func (m *Manager) AddCount(ctx context.Context, c *store.FilamentCount) error {
	c.Material = Material(c.Material)
	c.ColorName, c.Note = strings.TrimSpace(c.ColorName), strings.TrimSpace(c.Note)
	if c.Material == "" {
		return fmt.Errorf("%w: the count needs the material", ErrInput)
	}
	if c.Color = colorlab.Hex(c.Color); c.Color == "" {
		return fmt.Errorf("%w: the count needs the colour", ErrInput)
	}
	if c.Grams < 0 {
		return fmt.Errorf("%w: the amount cannot be below 0", ErrInput)
	}
	c.At = m.now()
	return m.store.AddFilamentCount(ctx, c)
}

// DeleteCount removes a count made by mistake.
func (m *Manager) DeleteCount(ctx context.Context, id int64) error {
	return m.store.DeleteFilamentCount(ctx, id)
}

// WriteOff takes filament of a stock line off the stock; all takes whatever is
// counted as left, w.Grams is then set to it.
func (m *Manager) WriteOff(ctx context.Context, w *store.FilamentWriteOff, all bool) error {
	w.Material, w.Color, w.Note = Material(w.Material), colorlab.Hex(w.Color), strings.TrimSpace(w.Note)
	if w.Reason != store.OffEmpty && w.Reason != store.OffThrown {
		return fmt.Errorf("%w: the reason is empty or thrown", ErrInput)
	}
	st, err := m.Stock(ctx)
	if err != nil {
		return err
	}
	for _, l := range st.Lines {
		if l.Material != w.Material || l.Color != w.Color {
			continue
		}
		switch {
		case l.Done:
			return fmt.Errorf("%w: nothing of it is left", ErrInput)
		case all:
			w.Grams = l.left
		case w.Grams <= 0:
			return fmt.Errorf("%w: the amount is more than 0", ErrInput)
		case w.Grams > l.LeftG:
			return fmt.Errorf("%w: only %.0f g are counted as left", ErrInput, l.LeftG)
		}
		w.ColorName, w.At = l.ColorName, m.now()
		return m.store.AddFilamentWriteOff(ctx, w)
	}
	return fmt.Errorf("%w: this filament is not in the stock", ErrInput)
}

// DeleteWriteOff takes a write-off back.
func (m *Manager) DeleteWriteOff(ctx context.Context, id int64) error {
	return m.store.DeleteFilamentWriteOff(ctx, id)
}

// StockLine is the filament of one material and colour (all brands).
type StockLine struct {
	Material  string   `json:"material"`
	Color     string   `json:"color"`
	ColorName string   `json:"color_name"`
	Brands    []string `json:"brands"`
	// Since is when the count starts: the first purchase or shelf count.
	Since     time.Time `json:"since"`
	LastCount time.Time `json:"last_count,omitzero"`
	BoughtG   float64   `json:"bought_g"` // since Since
	Spools    int       `json:"spools"`   // bought since Since
	UsedG     float64   `json:"used_g"`   // by prints since Since
	LeftG     float64   `json:"left_g"`
	Prints    int       `json:"prints"`
	// RanOut is how many spools of it the printers used up since Since. MaxG
	// (-1 = not known) is what can be left at most if all of them were of the
	// spools bought here: a check of LeftG, which is only counted.
	RanOut int     `json:"ran_out"`
	MaxG   float64 `json:"max_g"`
	OffG   float64 `json:"off_g"` // written off since Since
	// Done: all of it was written off and none came since. Prints of the
	// colour are then from filament the stock does not know (Unmatched).
	Done bool    `json:"done"`
	left float64 // LeftG not rounded
}

// Unmatched is filament prints used that is in no stock line: nothing of
// that material and colour was bought or counted, or all was written off.
type Unmatched struct {
	Material string  `json:"material"`
	Color    string  `json:"color"`
	UsedG    float64 `json:"used_g"`
	Prints   int     `json:"prints"`
}

// Stock is the filament left by material and colour.
type Stock struct {
	Lines     []StockLine              `json:"lines"`
	Unmatched []Unmatched              `json:"unmatched"`
	Counts    []store.FilamentCount    `json:"counts"`
	WriteOffs []store.FilamentWriteOff `json:"writeoffs"`
}

type stockEvent struct {
	at    time.Time
	kind  int // 0 count, 1 purchase, 2 print, 3 write-off (same time: in this order)
	grams float64
	n     int // spools of a purchase
	brand string
}

// Stock works the filament left out: for each material and colour the last
// shelf count (or the first purchase) plus the purchases after it, minus what
// the prints used after it and what was written off. Prints before it are not counted: nothing is
// known about that filament. Grams are what the slicer planned for each
// print (a failed one counts the part printed), not weighed.
func (m *Manager) Stock(ctx context.Context) (*Stock, error) {
	purchases, err := m.store.Purchases(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := m.store.FilamentCounts(ctx)
	if err != nil {
		return nil, err
	}
	uses, err := m.store.FilamentUses(ctx)
	if err != nil {
		return nil, err
	}
	runouts, err := m.store.SpoolRunouts(ctx)
	if err != nil {
		return nil, err
	}
	offs, err := m.store.FilamentWriteOffs(ctx)
	if err != nil {
		return nil, err
	}
	type line struct {
		StockLine
		events []stockEvent
		jobs   map[int64]bool
	}
	var lines []*line
	find := func(material, color string, used bool) *line {
		var best *line
		dist := 0.0
		for _, l := range lines {
			if l.Material != material {
				continue
			}
			d, ok := useDistance(l.Color, color)
			if !used {
				ok = d <= sameColor
			}
			if ok && (best == nil || d < dist) {
				best, dist = l, d
			}
		}
		return best
	}
	lineFor := func(material, color, name string) *line {
		if l := find(material, color, false); l != nil {
			if l.ColorName == "" {
				l.ColorName = name
			}
			return l
		}
		l := &line{StockLine: StockLine{Material: material, Color: color, ColorName: name, Brands: []string{}}, jobs: map[int64]bool{}}
		lines = append(lines, l)
		return l
	}
	// Oldest purchases first, so a line is named after its first colour.
	for i := len(purchases) - 1; i >= 0; i-- {
		p := purchases[i]
		day, err := time.ParseInLocation(time.DateOnly, p.BoughtOn, time.Local)
		if err != nil {
			continue
		}
		// Entered on the day it was bought: prints earlier that day were from
		// other spools, so the new filament counts from when it was entered.
		if c := p.CreatedAt.In(time.Local); c.After(day) && c.Format(time.DateOnly) == p.BoughtOn {
			day = c
		}
		for _, it := range p.Items {
			if it.Kind != store.ItemFilament || it.Color == "" {
				continue
			}
			l := lineFor(Material(it.Material), it.Color, it.ColorName)
			l.events = append(l.events, stockEvent{at: day, kind: 1, grams: float64(it.Qty) * it.UnitG, n: it.Qty, brand: it.Brand})
		}
	}
	for _, c := range counts {
		l := lineFor(Material(c.Material), colorlab.Hex(c.Color), c.ColorName)
		l.events = append(l.events, stockEvent{at: c.At, kind: 0, grams: c.Grams})
	}
	for _, w := range offs {
		if l := find(w.Material, w.Color, false); l != nil {
			l.events = append(l.events, stockEvent{at: w.At, kind: 3, grams: w.Grams})
		}
	}
	unmatched := map[string]*Unmatched{}
	var unmatchedKeys []string
	unknown := func(mat, col string, grams float64) {
		key := mat + col
		x := unmatched[key]
		if x == nil {
			x = &Unmatched{Material: mat, Color: col}
			unmatched[key] = x
			unmatchedKeys = append(unmatchedKeys, key)
		}
		x.UsedG += grams
		x.Prints++
	}
	for _, u := range uses {
		if u.Leftover {
			continue
		}
		mat, col := Material(u.Material), colorlab.Hex(u.Color)
		if l := find(mat, col, true); l != nil {
			l.events = append(l.events, stockEvent{at: u.At, kind: 2, grams: u.Grams, n: int(u.JobID)})
			continue
		}
		unknown(mat, col, u.Grams)
	}
	ranOut := map[*line][]time.Time{}
	for _, r := range runouts {
		if l := find(Material(r.Type), colorlab.Hex(r.Color), true); l != nil && r.Type != "" {
			ranOut[l] = append(ranOut[l], r.At)
		}
	}

	out := &Stock{Lines: []StockLine{}, Unmatched: []Unmatched{}, Counts: counts, WriteOffs: offs}
	for _, l := range lines {
		sort.SliceStable(l.events, func(i, j int) bool {
			if !l.events[i].at.Equal(l.events[j].at) {
				return l.events[i].at.Before(l.events[j].at)
			}
			return l.events[i].kind < l.events[j].kind
		})
		started := false
		for _, e := range l.events {
			switch e.kind {
			case 0:
				if !started {
					started, l.Since = true, e.at
				}
				l.LeftG, l.LastCount, l.Done = e.grams, e.at, false
			case 1:
				if !started {
					started, l.Since = true, e.at
				}
				l.LeftG += e.grams
				l.Done = false
				l.BoughtG += e.grams
				l.Spools += e.n
				if e.brand != "" && !contains(l.Brands, e.brand) {
					l.Brands = append(l.Brands, e.brand)
				}
			case 2:
				if !started {
					continue
				}
				if l.Done {
					unknown(l.Material, l.Color, e.grams)
					continue
				}
				l.LeftG -= e.grams
				l.UsedG += e.grams
				if !l.jobs[int64(e.n)] {
					l.jobs[int64(e.n)] = true
					l.Prints++
				}
			case 3:
				if !started {
					continue
				}
				l.LeftG -= e.grams
				l.OffG += e.grams
				if math.Abs(l.LeftG) < 0.5 {
					l.LeftG, l.Done = 0, true
				}
			}
		}
		l.left = l.LeftG
		l.LeftG, l.OffG = math.Round(l.LeftG), math.Round(l.OffG)
		l.UsedG = math.Round(l.UsedG)
		for _, at := range ranOut[l] {
			if started && at.After(l.Since) {
				l.RanOut++
			}
		}
		l.MaxG = -1
		if l.Spools > 0 && l.LastCount.IsZero() {
			l.MaxG = math.Round(max(l.BoughtG-float64(l.RanOut)*l.BoughtG/float64(l.Spools)-max(l.OffG, 0), 0))
		}
		out.Lines = append(out.Lines, l.StockLine)
	}
	sort.SliceStable(out.Lines, func(i, j int) bool {
		if out.Lines[i].Material != out.Lines[j].Material {
			return out.Lines[i].Material < out.Lines[j].Material
		}
		return out.Lines[i].LeftG > out.Lines[j].LeftG
	})
	for _, k := range unmatchedKeys {
		x := *unmatched[k]
		x.UsedG = math.Round(x.UsedG)
		out.Unmatched = append(out.Unmatched, x)
	}
	return out, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
