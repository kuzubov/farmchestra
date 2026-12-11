// Package groups puts the farm's printers into groups: "all printers", one
// group per printer model (both computed from the live printer list) and
// groups made by the user. Print projects name groups and single printers to
// say where they may (or may not) be printed.
package groups

import (
	"context"
	"sort"
	"strings"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Kinds of groups.
const (
	KindAll    = "all"
	KindModel  = "model"
	KindCustom = "custom"
)

// AllID is the id of the group of every printer in the farm.
const AllID = "all"

// Group is a named set of printers.
type Group struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Model      string   `json:"model,omitempty"` // for model groups
	PrinterIDs []string `json:"printer_ids"`
}

// ModelOf is the model name a printer is grouped by.
func ModelOf(p printer.Status) string {
	if p.ProductName != "" {
		return p.ProductName
	}
	if p.Model != "" {
		return p.Model
	}
	return p.Brand
}

// ModelID is the id of the group of one printer model.
func ModelID(model string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(model) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return "model:" + strings.TrimSuffix(b.String(), "-")
}

// Build returns all groups: "all", the model groups (by name), then the user's
// groups. Members of user groups that are no longer in the farm are dropped.
func Build(printers []printer.Status, custom []store.Group) []Group {
	all := Group{ID: AllID, Name: "All printers", Kind: KindAll, PrinterIDs: []string{}}
	byModel := map[string]*Group{}
	inFarm := map[string]bool{}
	for _, p := range printers {
		inFarm[p.ID] = true
		all.PrinterIDs = append(all.PrinterIDs, p.ID)
		m := ModelOf(p)
		id := ModelID(m)
		g := byModel[id]
		if g == nil {
			g = &Group{ID: id, Name: m, Kind: KindModel, Model: m, PrinterIDs: []string{}}
			byModel[id] = g
		}
		g.PrinterIDs = append(g.PrinterIDs, p.ID)
	}
	out := []Group{all}
	models := make([]*Group, 0, len(byModel))
	for _, g := range byModel {
		models = append(models, g)
	}
	sort.Slice(models, func(i, j int) bool { return strings.ToLower(models[i].Name) < strings.ToLower(models[j].Name) })
	for _, g := range models {
		out = append(out, *g)
	}
	for _, c := range custom {
		g := Group{ID: c.ID, Name: c.Name, Kind: KindCustom, PrinterIDs: []string{}}
		for _, id := range c.PrinterIDs {
			if inFarm[id] {
				g.PrinterIDs = append(g.PrinterIDs, id)
			}
		}
		out = append(out, g)
	}
	return out
}

// Resolve turns allow and deny lists of group and printer ids into the
// printers that remain: everything allowed minus everything denied. Unknown
// ids (a deleted group or printer) are ignored. The result keeps farm order.
func Resolve(all []Group, allow, deny []string) []string {
	byID := map[string]Group{}
	order := []string{}
	for _, g := range all {
		byID[g.ID] = g
		if g.Kind == KindAll {
			order = g.PrinterIDs
		}
	}
	inFarm := map[string]bool{}
	for _, id := range order {
		inFarm[id] = true
	}
	expand := func(ids []string) map[string]bool {
		set := map[string]bool{}
		for _, id := range ids {
			if g, ok := byID[id]; ok {
				for _, p := range g.PrinterIDs {
					set[p] = true
				}
			} else if inFarm[id] {
				set[id] = true
			}
		}
		return set
	}
	allowed, denied := expand(allow), expand(deny)
	out := []string{}
	for _, id := range order {
		if allowed[id] && !denied[id] {
			out = append(out, id)
		}
	}
	return out
}

// Source gives the current printers and the user's groups.
type Source struct {
	Printers func() []printer.Status
	Store    *store.Store
}

// List returns all groups now.
func (s Source) List(ctx context.Context) ([]Group, error) {
	custom, err := s.Store.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	return Build(s.Printers(), custom), nil
}
