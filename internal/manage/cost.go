package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/store"
)

// CostSettings are the prices the cost report needs besides the purchases.
type CostSettings struct {
	Currency string  `json:"currency"`
	KWhPrice float64 `json:"kwh_price"` // electricity, per kWh
	// Watts is the average power of a printer model while it prints, IdleWatts
	// while it is on and not printing (every printer of a model the same).
	Watts     map[string]float64 `json:"watts"`
	IdleWatts map[string]float64 `json:"idle_watts"`
	// FilamentKg is the price per kg of filament no purchase gives a price for.
	FilamentKg float64 `json:"filament_kg"`
}

const costSettingsKey = "cost_settings"

// defaultWatts is a typical average power while printing PLA/PETG (heated
// bed, hot end, fans; more with a heated chamber).
func defaultWatts(model string) float64 {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "h2d"):
		return 200
	case strings.Contains(m, "h2s"):
		return 180
	case strings.Contains(m, "a2"), strings.Contains(m, "a1"):
		return 120
	case strings.Contains(m, "k2"):
		return 250
	}
	return 150
}

// CostSettings returns the saved settings with defaults for what is not set.
func (m *Manager) CostSettings(ctx context.Context) (CostSettings, error) {
	var s CostSettings
	raw, err := m.store.Setting(ctx, costSettingsKey)
	if err != nil {
		return s, err
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &s)
	}
	if s.Watts == nil {
		s.Watts = map[string]float64{}
	}
	if s.IdleWatts == nil {
		s.IdleWatts = map[string]float64{}
	}
	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return s, err
	}
	for _, p := range printers {
		if p.Model != "" && s.Watts[p.Model] <= 0 {
			s.Watts[p.Model] = defaultWatts(p.Model)
		}
		if p.Model != "" && s.IdleWatts[p.Model] <= 0 {
			s.IdleWatts[p.Model] = defaultIdleWatts(p.Model)
		}
	}
	if s.Currency == "" {
		s.Currency = "EUR"
		if list, err := m.store.Purchases(ctx); err == nil {
			for _, p := range list { // newest first
				if p.Currency != "" {
					s.Currency = p.Currency
					break
				}
			}
		}
	}
	if s.KWhPrice <= 0 {
		s.KWhPrice = 0.30
	}
	return s, nil
}

// SaveCostSettings checks and keeps the settings.
func (m *Manager) SaveCostSettings(ctx context.Context, s CostSettings) (CostSettings, error) {
	s.Currency = strings.ToUpper(strings.TrimSpace(s.Currency))
	if s.KWhPrice < 0 || s.FilamentKg < 0 {
		return s, fmt.Errorf("%w: prices cannot be below 0", ErrInput)
	}
	for k, w := range s.Watts {
		if w < 0 || w > 5000 {
			return s, fmt.Errorf("%w: power of %s must be from 0 to 5000 W", ErrInput, k)
		}
	}
	for k, w := range s.IdleWatts {
		if w < 0 || w > 2000 {
			return s, fmt.Errorf("%w: idle power of %s must be from 0 to 2000 W", ErrInput, k)
		}
	}
	b, _ := json.Marshal(s)
	if err := m.store.SetSetting(ctx, costSettingsKey, string(b)); err != nil {
		return s, err
	}
	return m.CostSettings(ctx)
}

// FilamentPrice is the price of one material and colour.
type FilamentPrice struct {
	Material  string  `json:"material"`
	Color     string  `json:"color"`
	ColorName string  `json:"color_name"`
	PerKg     float64 `json:"per_kg"`
	BoughtG   float64 `json:"bought_g"` // in the purchases the price comes from
}

// CostSum sums up the cost of prints.
type CostSum struct {
	Prints int `json:"prints"`
	Good   int `json:"good"`   // finished and not found bad
	Failed int `json:"failed"` // failed, canceled, found bad, unknown end
	// Units and BadUnits: the finished products of a series one by one, any
	// other print is one.
	Units    int `json:"units"`
	BadUnits int `json:"bad_units"`
	// Parts of the good prints made only some things of a plate again: no
	// units, their cost belongs to the plate they complete.
	Parts    int     `json:"parts,omitempty"`
	Grams    float64 `json:"grams"`
	Hours    float64 `json:"hours"`
	KWh      float64 `json:"kwh"`
	Material float64 `json:"material"`
	Power    float64 `json:"power"`
	Total    float64 `json:"total"`
	Waste    float64 `json:"waste"`    // the cost of what was not good
	PerGood  float64 `json:"per_good"` // total / units (the waste included), 0 = no good one
	// Guessed: grams priced by the material average or the default price
	// (nothing of that material and colour was bought with a price).
	GuessedG float64 `json:"guessed_g"`
}

func (s *CostSum) add(o CostSum) {
	s.Prints += o.Prints
	s.Good += o.Good
	s.Failed += o.Failed
	s.Units += o.Units
	s.BadUnits += o.BadUnits
	s.Parts += o.Parts
	s.Grams += o.Grams
	s.Hours += o.Hours
	s.KWh += o.KWh
	s.Material += o.Material
	s.Power += o.Power
	s.Total += o.Total
	s.Waste += o.Waste
	s.GuessedG += o.GuessedG
}

func (s *CostSum) finish() {
	if s.Units > 0 {
		s.PerGood = s.Total / float64(s.Units)
	}
	r2 := func(v *float64) { *v = math.Round(*v*100) / 100 }
	for _, v := range []*float64{&s.Grams, &s.Hours, &s.KWh, &s.Material, &s.Power, &s.Total, &s.Waste, &s.PerGood, &s.GuessedG} {
		r2(v)
	}
}

// CostFilament is one filament of a print.
type CostFilament struct {
	Material string  `json:"material"`
	Color    string  `json:"color"`
	Grams    float64 `json:"grams"`
	PerKg    float64 `json:"per_kg"`
	Cost     float64 `json:"cost"`
	Guessed  bool    `json:"guessed"` // price not from a purchase of this colour
}

// CostPrint is one print.
type CostPrint struct {
	JobID     int64          `json:"job_id"`
	PrinterID string         `json:"printer_id"`
	Label     string         `json:"label"`
	Model     string         `json:"model"`
	Name      string         `json:"name"`
	End       time.Time      `json:"end"`
	Result    string         `json:"result"`
	Rejected  bool           `json:"rejected"`
	PhotoID   int64          `json:"photo_id,omitempty"`
	Filaments []CostFilament `json:"filaments"`
	// Shared: other products were on the plate too; the figures are its part.
	Shared bool `json:"shared,omitempty"`
	// Metered: the electricity is a meter reading of this print, not hours x power.
	Metered bool `json:"metered,omitempty"`
	CostSum
}

// CostPlate is what one good print of a plate of a variant cost (of a series:
// one product of it): all its prints, the failed ones too, shared over Units.
type CostPlate struct {
	Plate    int     `json:"plate"` // 0 = not known
	Name     string  `json:"name"`
	Prints   int     `json:"prints"`
	Good     int     `json:"good"`
	Units    int     `json:"units"`
	Parts    int     `json:"parts,omitempty"` // see CostSum
	Grams    float64 `json:"grams"`
	Hours    float64 `json:"hours"`
	Material float64 `json:"material"`
	Power    float64 `json:"power"`
	Total    float64 `json:"total"`
}

// CostCopy is what one copy of a variant costs: one good print of every plate.
type CostCopy struct {
	Grams    float64 `json:"grams"`
	Hours    float64 `json:"hours"`
	Material float64 `json:"material"`
	Power    float64 `json:"power"`
	Total    float64 `json:"total"`
	Plates   int     `json:"plates"` // plates of the variant (its slicer project, else the plates printed)
	Priced   int     `json:"priced"` // plates with a good print in the period
	Copies   int     `json:"copies"` // whole copies made in the period (fewest units of a plate)
}

// CostVariant is the prints of one variant (folder) of a project.
type CostVariant struct {
	Name    string      `json:"name"`
	Sum     CostSum     `json:"sum"`
	Prints  []CostPrint `json:"prints"`             // newest first
	PhotoID int64       `json:"photo_id,omitempty"` // newest photo of a good print
	Plates  []CostPlate `json:"plates"`             // by plate number
	Copy    CostCopy    `json:"copy"`
}

// copyCost works out the cost of one copy from the prints of each plate;
// plates is the number of plates of the variant's project (0 = not known).
func (v *CostVariant) copyCost(byPlate map[int]*CostPlate, plates int) {
	v.Plates = []CostPlate{}
	for _, pl := range byPlate {
		v.Plates = append(v.Plates, *pl)
	}
	sort.Slice(v.Plates, func(a, b int) bool { return v.Plates[a].Plate < v.Plates[b].Plate })
	c := CostCopy{Plates: plates}
	if c.Plates < len(v.Plates) {
		c.Plates = len(v.Plates)
	}
	copies := -1
	r2 := func(x float64) float64 { return math.Round(x*100) / 100 }
	for i := range v.Plates {
		pl := &v.Plates[i]
		if pl.Units > 0 {
			n := float64(pl.Units)
			pl.Grams, pl.Hours, pl.Material, pl.Power, pl.Total = pl.Grams/n, pl.Hours/n, pl.Material/n, pl.Power/n, pl.Total/n
			c.Grams += pl.Grams
			c.Hours += pl.Hours
			c.Material += pl.Material
			c.Power += pl.Power
			c.Total += pl.Total
			c.Priced++
		}
		if copies < 0 || pl.Units < copies {
			copies = pl.Units
		}
		pl.Grams, pl.Hours, pl.Material, pl.Power, pl.Total = r2(pl.Grams), r2(pl.Hours), r2(pl.Material), r2(pl.Power), r2(pl.Total)
	}
	if c.Priced == c.Plates && copies > 0 {
		c.Copies = copies
	}
	c.Grams, c.Hours, c.Material, c.Power, c.Total = r2(c.Grams), r2(c.Hours), r2(c.Material), r2(c.Power), r2(c.Total)
	v.Copy = c
}

// slicerPlates gives the number of plates of every slicer project of a
// project by its path (0 = not known).
func (m *Manager) slicerPlates(ctx context.Context, projectID int64) map[string]int {
	out := map[string]int{}
	files, err := m.store.ProjectFiles(ctx, projectID)
	if err != nil {
		return out
	}
	for _, f := range files {
		var meta struct {
			Plates []json.RawMessage `json:"plates"`
		}
		if f.Kind == "slicer" && json.Unmarshal(f.Meta, &meta) == nil {
			out[f.Path] = len(meta.Plates)
		}
	}
	return out
}

// CostProject is the prints of one project (ID 0: not sent by the farm).
type CostProject struct {
	ID       int64         `json:"id"`
	Code     string        `json:"code"`
	Name     string        `json:"name"`
	Deleted  bool          `json:"deleted"`
	Category string        `json:"category"` // "" = none
	OneOff   bool          `json:"one_off"`
	Sum      CostSum       `json:"sum"`
	Variants []CostVariant `json:"variants"`
	PhotoID  int64         `json:"photo_id,omitempty"` // newest photo of a good print
}

// CostReport is the cost of the prints that ended in a period.
type CostReport struct {
	From     time.Time       `json:"from"`
	To       time.Time       `json:"to"`
	Settings CostSettings    `json:"settings"`
	Prices   []FilamentPrice `json:"prices"`
	Total    CostSum         `json:"total"`
	Projects []CostProject   `json:"projects"`
	// Power of every printer, and the electricity of the printers while on and
	// not printing (not in Total: it belongs to no print).
	Power     []PrinterPower `json:"power"`
	Idle      []IdlePower    `json:"idle"`
	IdleKWh   float64        `json:"idle_kwh"`
	IdleCost  float64        `json:"idle_cost"`
	IdleHours float64        `json:"idle_hours"`
	// WithIdle: Total.Total and the idle electricity; PerGoodWithIdle shares it
	// over the units.
	WithIdle        float64 `json:"with_idle"`
	PerGoodWithIdle float64 `json:"per_good_with_idle"`
}

// priceBook gives the price per gram of a material and colour.
type priceBook struct {
	lines    []FilamentPrice
	money    []float64
	byMat    map[string][2]float64 // material -> money, grams
	fallback float64               // per gram
}

func (b *priceBook) add(material, color, name string, money, grams float64) {
	for i, l := range b.lines {
		if l.Material == material && colorlab.Distance(l.Color, color) <= sameColor {
			b.lines[i].BoughtG += grams
			b.money[i] += money
			return
		}
	}
	b.lines = append(b.lines, FilamentPrice{Material: material, Color: color, ColorName: name, BoughtG: grams})
	b.money = append(b.money, money)
}

// perGram returns the price of a gram and whether it is guessed.
func (b *priceBook) perGram(material, color string) (float64, bool) {
	best, dist := -1, 0.0
	for i, l := range b.lines {
		if l.Material != material || l.BoughtG <= 0 {
			continue
		}
		if d, ok := useDistance(l.Color, color); ok && (best < 0 || d < dist) {
			best, dist = i, d
		}
	}
	if best >= 0 {
		return b.money[best] / b.lines[best].BoughtG, false
	}
	if v := b.byMat[material]; v[1] > 0 {
		return v[0] / v[1], true
	}
	return b.fallback, true
}

// prices builds the price book from the purchases in the currency: an item's
// own price, else its share by weight of the order's price not given per item.
func prices(purchases []store.Purchase, currency string, defaultKg float64) *priceBook {
	b := &priceBook{byMat: map[string][2]float64{}}
	for i := len(purchases) - 1; i >= 0; i-- { // oldest first: lines named after the first colour
		p := purchases[i]
		if p.Currency != "" && !strings.EqualFold(p.Currency, currency) {
			continue
		}
		priced, unpricedG := 0.0, 0.0
		for _, it := range p.Items {
			priced += it.Price
			if it.Price == 0 && it.Kind == store.ItemFilament {
				unpricedG += float64(it.Qty) * it.UnitG
			}
		}
		rest := p.Price - priced
		for _, it := range p.Items {
			if it.Kind != store.ItemFilament || it.Color == "" {
				continue
			}
			g := float64(it.Qty) * it.UnitG
			money := it.Price
			if money == 0 && rest > 0 && unpricedG > 0 {
				money = rest * g / unpricedG
			}
			if g <= 0 || money <= 0 {
				continue
			}
			b.add(Material(it.Material), colorlab.Hex(it.Color), it.ColorName, money, g)
		}
	}
	allMoney, allG := 0.0, 0.0
	for i, l := range b.lines {
		v := b.byMat[l.Material]
		b.byMat[l.Material] = [2]float64{v[0] + b.money[i], v[1] + l.BoughtG}
		allMoney += b.money[i]
		allG += l.BoughtG
		b.lines[i].PerKg = math.Round(b.money[i]/l.BoughtG*1000*100) / 100
	}
	switch {
	case defaultKg > 0:
		b.fallback = defaultKg / 1000
	case allG > 0:
		b.fallback = allMoney / allG
	}
	return b
}

// variantOf names the variant of a printed project file: the folder under
// slicer/ (slicer/<variant>/x.3mf), else the file name.
func variantOf(projectPath, jobName string) string {
	if projectPath == "" {
		return jobName
	}
	parts := strings.Split(projectPath, "/")
	if len(parts) >= 3 && parts[0] == "slicer" {
		return parts[1]
	}
	base := path.Base(projectPath)
	return strings.TrimSuffix(base, path.Ext(base))
}

// Cost works out what the prints that ended in [from, to) cost: filament by
// the purchase prices, electricity by the print hours.
func (m *Manager) Cost(ctx context.Context, from, to time.Time) (*CostReport, error) {
	set, err := m.CostSettings(ctx)
	if err != nil {
		return nil, err
	}
	purchases, err := m.store.Purchases(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := m.store.CostJobs(ctx, from, to)
	if err != nil {
		return nil, err
	}
	uses, err := m.store.FilamentUses(ctx)
	if err != nil {
		return nil, err
	}
	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return nil, err
	}
	type pinfo struct{ label, model string }
	pi := map[string]pinfo{}
	for _, p := range printers {
		pi[p.ID] = pinfo{p.Label, p.Model}
	}
	usesOf := map[int64][]store.FilamentUse{}
	for _, u := range uses {
		usesOf[u.JobID] = append(usesOf[u.JobID], u)
	}
	power, plist, metered, err := m.powerOf(ctx, set)
	if err != nil {
		return nil, err
	}
	book := prices(purchases, set.Currency, set.FilamentKg)
	if set.FilamentKg <= 0 {
		set.FilamentKg = math.Round(book.fallback*1000*100) / 100
	}

	r := &CostReport{From: from, To: to, Settings: set, Prices: book.lines, Projects: []CostProject{}}
	if r.Prices == nil {
		r.Prices = []FilamentPrice{}
	}
	projects := map[int64]*CostProject{}
	variants := map[int64]map[string]*CostVariant{}
	// The plates of every variant, by slicer project: another one may have
	// taken its place.
	plates := map[*CostVariant]map[string]map[int]*CostPlate{}
	lastPath := map[*CostVariant]string{}
	files := map[int64]map[string]int{}
	filesOf := func(id int64) map[string]int {
		if files[id] == nil {
			files[id] = m.slicerPlates(ctx, id)
		}
		return files[id]
	}
	products, err := m.store.ProjectInfos(ctx)
	if err != nil {
		return nil, err
	}
	var order []int64
	for _, j := range partsOf(jobs, products, filesOf) {
		info := pi[j.PrinterID]
		c := CostPrint{JobID: j.ID, PrinterID: j.PrinterID, Label: info.label, Model: info.model, Name: j.Name, End: j.End,
			Result: j.Result, Rejected: j.Rejected, PhotoID: j.PhotoID, Filaments: []CostFilament{}, Shared: j.share < 1}
		c.Prints = 1
		c.Units, c.BadUnits = j.units()
		if wentWell(j.Result, j.Rejected, j.Pieces, j.Good) {
			c.Good = 1
			if j.Only {
				c.Parts = 1
			}
		} else {
			c.Failed = 1
		}
		for _, u := range usesOf[j.ID] {
			u.Grams *= j.share
			mat, col := Material(u.Material), colorlab.Hex(u.Color)
			pg, guessed := book.perGram(mat, col)
			f := CostFilament{Material: mat, Color: col, Grams: math.Round(u.Grams*100) / 100, PerKg: math.Round(pg*1000*100) / 100,
				Cost: math.Round(u.Grams*pg*100) / 100, Guessed: guessed}
			c.Filaments = append(c.Filaments, f)
			c.Grams += u.Grams
			c.Material += u.Grams * pg
			if guessed {
				c.GuessedG += u.Grams
			}
		}
		if j.End.After(j.Start) && !j.Start.IsZero() {
			c.Hours = j.End.Sub(j.Start).Hours() * j.share
		}
		if kwh, ok := metered[j.ID]; ok {
			c.KWh, c.Metered = kwh*j.share, true
		} else {
			w := defaultWatts(info.model)
			if pp := power[j.PrinterID]; pp != nil {
				w = pp.PrintW
			} else if set.Watts[info.model] > 0 {
				w = set.Watts[info.model]
			}
			c.KWh = c.Hours * w / 1000
		}
		c.Power = c.KWh * set.KWhPrice
		c.Total = c.Material + c.Power
		if all := c.Units + c.BadUnits; j.Pieces > 0 && all > 0 {
			c.Waste = c.Total * float64(c.BadUnits) / float64(all)
		} else if c.Good == 0 {
			c.Waste = c.Total
		} else if j.BadShare > 0 {
			c.Waste = c.Total * min(j.BadShare, 1)
		}

		p := projects[j.ProjectID]
		if p == nil {
			p = &CostProject{ID: j.ProjectID, Variants: []CostVariant{}}
			if j.ProjectID > 0 {
				p.Code, p.Name, p.Deleted = store.ProjectCode(j.ProjectID), j.ProjectName, j.ProjectGone
				p.Category, p.OneOff = j.Category, j.OneOff
			} else {
				p.Name = "Not sent by the farm"
			}
			projects[j.ProjectID] = p
			variants[j.ProjectID] = map[string]*CostVariant{}
			order = append(order, j.ProjectID)
		}
		vname := j.variant
		v := variants[j.ProjectID][vname]
		if v == nil {
			v = &CostVariant{Name: vname}
			variants[j.ProjectID][vname] = v
		}
		if plates[v] == nil {
			plates[v] = map[string]map[int]*CostPlate{}
		}
		if plates[v][j.ProjectPath] == nil {
			plates[v][j.ProjectPath] = map[int]*CostPlate{}
		}
		lastPath[v] = j.ProjectPath // jobs are oldest first
		pl := plates[v][j.ProjectPath][j.Plate]
		if pl == nil {
			pl = &CostPlate{Plate: j.Plate}
			plates[v][j.ProjectPath][j.Plate] = pl
		}
		if pl.Name == "" && !j.Only { // that of a part print names the parts
			pl.Name = j.PlateName
		}
		pl.Prints++
		pl.Good += c.Good
		pl.Units += c.Units
		pl.Parts += c.Parts
		pl.Grams += c.Grams
		pl.Hours += c.Hours
		pl.Material += c.Material
		pl.Power += c.Power
		pl.Total += c.Total
		v.Sum.add(c.CostSum)
		p.Sum.add(c.CostSum)
		whole := c.CostSum // a shared plate is one print of the farm
		whole.Prints, whole.Good, whole.Failed = 0, 0, 0
		if j.first {
			whole.Prints = 1
			if whole.Failed = 1; j.good {
				whole.Good, whole.Failed = 1, 0
			}
		}
		r.Total.add(whole)
		if c.Good == 1 && c.PhotoID > 0 {
			p.PhotoID, v.PhotoID = c.PhotoID, c.PhotoID // jobs are oldest first: the newest wins
		}
		c.finish()
		v.Prints = append(v.Prints, c)
	}
	for _, id := range order {
		p := projects[id]
		for _, v := range variants[id] {
			sort.Slice(v.Prints, func(a, b int) bool { return v.Prints[a].End.After(v.Prints[b].End) })
			v.Sum.finish()
			// The plates of a project that was replaced in the period are
			// others: the cost of a copy is that of the newest project, the
			// copies made are those of all.
			copies := 0
			for path, byPlate := range plates[v] {
				if path != lastPath[v] {
					old := CostVariant{}
					old.copyCost(byPlate, filesOf(id)[path])
					copies += old.Copy.Copies
				}
			}
			v.copyCost(plates[v][lastPath[v]], filesOf(id)[lastPath[v]])
			v.Copy.Copies += copies
			p.Variants = append(p.Variants, *v)
		}
		sort.Slice(p.Variants, func(a, b int) bool { return p.Variants[a].Sum.Total > p.Variants[b].Sum.Total })
		p.Sum.finish()
		r.Projects = append(r.Projects, *p)
	}
	sort.SliceStable(r.Projects, func(a, b int) bool {
		if (r.Projects[a].ID == 0) != (r.Projects[b].ID == 0) {
			return r.Projects[b].ID == 0 // prints not sent by the farm last
		}
		return r.Projects[a].Sum.Total > r.Projects[b].Sum.Total
	})
	r.Total.finish()
	r.Power = []PrinterPower{}
	for _, p := range plist {
		q := *p
		q.Readings = nil
		r.Power = append(r.Power, q)
	}
	idle, err := m.idlePower(ctx, from, to, plist, set.KWhPrice)
	if err != nil {
		return nil, err
	}
	r.Idle = idle
	for _, ip := range idle {
		r.IdleKWh += ip.KWh
		r.IdleCost += ip.Cost
		r.IdleHours += ip.Hours
	}
	r.WithIdle = r.Total.Total + r.IdleCost
	if r.Total.Units > 0 {
		r.PerGoodWithIdle = r.WithIdle / float64(r.Total.Units)
	}
	for _, v := range []*float64{&r.IdleKWh, &r.IdleCost, &r.IdleHours, &r.WithIdle, &r.PerGoodWithIdle} {
		*v = math.Round(*v*100) / 100
	}
	return r, nil
}
