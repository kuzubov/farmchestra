package manage

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// SummaryCount is what a set of prints made: prints, good and failed ones,
// filament and printer hours, and whole sets (every plate printed well; the
// good products of a series count one by one).
type SummaryCount struct {
	Prints int     `json:"prints"`
	Good   int     `json:"good"`
	Failed int     `json:"failed"`
	Grams  float64 `json:"grams"`
	Hours  float64 `json:"hours"`
	Sets   int     `json:"sets"`
}

func (c *SummaryCount) add(o SummaryCount) {
	c.Prints += o.Prints
	c.Good += o.Good
	c.Failed += o.Failed
	c.Grams += o.Grams
	c.Hours += o.Hours
	c.Sets += o.Sets
}

func (c *SummaryCount) round() {
	c.Grams = math.Round(c.Grams*10) / 10
	c.Hours = math.Round(c.Hours*100) / 100
}

// SummaryVariant is the prints of one variant.
type SummaryVariant struct {
	Name   string `json:"name"`
	Plates int    `json:"plates"` // plates of its slicer project (else the plates printed)
	SummaryCount
	Last time.Time `json:"last,omitempty"` // end of its newest print
}

// SummaryOrder is a one-off order made for the product.
type SummaryOrder struct {
	ID        int64     `json:"id"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	OrderRef  string    `json:"order_ref,omitempty"`
	Deleted   bool      `json:"deleted"`
	CreatedAt time.Time `json:"created_at"`
	DeletedAt time.Time `json:"deleted_at,omitempty"`
	SummaryCount
	Variants []SummaryVariant `json:"variants"`
	Last     time.Time        `json:"last,omitempty"`
}

// ProductSummary is everything printed of a product: its own variants and the
// one-off orders made for it.
type ProductSummary struct {
	ProjectID   int64            `json:"project_id"`
	Own         SummaryCount     `json:"own"`
	Variants    []SummaryVariant `json:"variants"`
	Orders      []SummaryOrder   `json:"orders"`
	OrdersTotal SummaryCount     `json:"orders_total"`
	All         SummaryCount     `json:"all"`
}

// Summary adds up the finished prints of a product and of its one-off orders.
func (m *Manager) Summary(ctx context.Context, projectID int64) (*ProductSummary, error) {
	jobs, err := m.store.CostJobs(ctx, time.Time{}, time.Now().AddDate(1, 0, 0))
	if err != nil {
		return nil, err
	}
	uses, err := m.store.FilamentUses(ctx)
	if err != nil {
		return nil, err
	}
	live, err := m.store.Orders(ctx, projectID)
	if err != nil {
		return nil, err
	}
	gone, err := m.store.DeletedOrders(ctx, projectID)
	if err != nil {
		return nil, err
	}
	grams := map[int64]float64{}
	for _, u := range uses {
		grams[u.JobID] += u.Grams
	}
	products, err := m.store.ProjectInfos(ctx)
	if err != nil {
		return nil, err
	}
	files := map[int64]map[string]int{}
	byProject := map[int64][]jobPart{}
	for _, j := range partsOf(jobs, products, func(id int64) map[string]int {
		if files[id] == nil {
			files[id] = m.slicerPlates(ctx, id)
		}
		return files[id]
	}) {
		if j.ProjectID > 0 {
			byProject[j.ProjectID] = append(byProject[j.ProjectID], j)
		}
	}
	// The plate the farm made for a mixed series tells what it printed itself.
	for _, j := range jobs {
		if j.ProjectID == projectID && len(j.Kinds) > 0 {
			j.Kinds = nil
			byProject[projectID] = append(byProject[projectID], partsOf([]store.CostJob{j}, nil, nil)...)
		}
	}

	s := &ProductSummary{ProjectID: projectID, Orders: []SummaryOrder{}}
	s.Variants = summarize(byProject[projectID], grams, m.slicerPlates(ctx, projectID))
	for _, v := range s.Variants {
		s.Own.add(v.SummaryCount)
	}
	order := func(o SummaryOrder, plates map[string]int) {
		o.Variants = summarize(byProject[o.ID], grams, plates)
		for _, v := range o.Variants {
			o.add(v.SummaryCount)
			if v.Last.After(o.Last) {
				o.Last = v.Last
			}
		}
		o.round()
		s.OrdersTotal.add(o.SummaryCount)
		s.Orders = append(s.Orders, o)
	}
	for _, p := range live {
		order(SummaryOrder{ID: p.ID, Code: p.Code, Name: p.Name, OrderRef: p.OrderRef, CreatedAt: p.CreatedAt}, m.slicerPlates(ctx, p.ID))
	}
	for _, d := range gone {
		// The files of a deleted order are gone: its plates are the ones printed.
		order(SummaryOrder{ID: d.ProjectID, Code: d.Code, Name: d.Name, OrderRef: d.OrderRef, Deleted: true, CreatedAt: d.CreatedAt, DeletedAt: d.DeletedAt}, nil)
	}
	sort.SliceStable(s.Orders, func(a, b int) bool { return s.Orders[a].CreatedAt.After(s.Orders[b].CreatedAt) })
	s.All = s.Own
	s.All.add(s.OrdersTotal)
	s.Own.round()
	s.OrdersTotal.round()
	s.All.round()
	return s, nil
}

// summarize groups the prints of one project by variant. A set is one good
// print of every plate of the variant: the fewest good ones of a plate. When
// another slicer project took the place of the variant's, its plates are
// others: the sets of every project are counted on their own and added up.
// plates gives the plates of each slicer project by path (nil = not known).
func summarize(jobs []jobPart, grams map[int64]float64, plates map[string]int) []SummaryVariant {
	type acc struct {
		v    *SummaryVariant
		good map[string]map[int]int // by slicer project, then by plate
	}
	vars := map[string]*acc{}
	var names []string
	for _, j := range jobs {
		name := j.variant
		a := vars[name]
		if a == nil {
			a = &acc{v: &SummaryVariant{Name: name}, good: map[string]map[int]int{}}
			vars[name] = a
			names = append(names, name)
		}
		v := a.v
		v.Prints++
		if wentWell(j.Result, j.Rejected, j.Pieces, j.Good) {
			v.Good++
		} else {
			v.Failed++
		}
		if n, _ := j.units(); n > 0 {
			if a.good[j.ProjectPath] == nil {
				a.good[j.ProjectPath] = map[int]int{}
			}
			a.good[j.ProjectPath][j.Plate] += n
		}
		v.Grams += grams[j.ID] * j.share
		if !j.Start.IsZero() && j.End.After(j.Start) {
			v.Hours += j.End.Sub(j.Start).Hours() * j.share
		}
		if j.End.After(v.Last) {
			v.Last = j.End
		}
	}
	now := map[string]int{} // plates of the variants' projects of today
	for p, n := range plates {
		now[variantOf(p, "")] = max(now[variantOf(p, "")], n)
	}
	sort.Strings(names)
	out := []SummaryVariant{}
	for _, name := range names {
		a := vars[name]
		v := a.v
		printed := 0
		for path, good := range a.good {
			sets, n := wholeSets(good, plates[path])
			v.Sets += sets
			printed = max(printed, n)
		}
		if v.Plates = now[name]; v.Plates == 0 {
			v.Plates = printed
		}
		v.round()
		out = append(out, *v)
	}
	return out
}

// wholeSets counts the whole sets in the good prints of each plate of one
// slicer project with so many plates (0 = not known: the plates printed). It
// also returns the number of plates it went by.
func wholeSets(good map[int]int, plates int) (sets, of int) {
	if plates == 0 {
		for p := range good {
			plates = max(plates, p)
		}
		plates = max(plates, 1) // plate not recorded (old prints): one plate
	}
	if len(good) == 1 && good[0] > 0 {
		return good[0], plates // plate not recorded
	}
	sets = good[1]
	for p := 2; p <= plates; p++ {
		sets = min(sets, good[p])
	}
	return sets, plates
}
