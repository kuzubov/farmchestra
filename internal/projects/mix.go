package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kuzubov/farmchestra/internal/store"
)

// MixPart is a kind of product for CreateMix: a variant of a product, whose
// slicer projects hold one product each.
type MixPart struct {
	Name   string
	Files  []File // the slicer projects of the variant, one per printer model
	Amount int    // products wanted: sets the share of the kind on a plate
}

// CreateMix makes a one-off project that prints several kinds on one plate
// (see Combine), with a slicer project for every printer model all kinds have
// one for.
func (m *Manager) CreateMix(ctx context.Context, name string, parts []MixPart) (*store.Project, error) {
	if m.slicing == nil {
		return nil, fmt.Errorf("%w: slicing is off", ErrCombine)
	}
	if len(parts) < 2 {
		return nil, fmt.Errorf("%w: it takes at least two", ErrCombine)
	}
	kindOf := store.ProjectOneOff
	p, err := m.Create(ctx, Input{Name: &name, Kind: &kindOf})
	if err != nil {
		return nil, err
	}
	amounts := make([]int, len(parts))
	for i, part := range parts {
		amounts[i] = part.Amount
	}
	each, made := setOf(amounts), 0
	for i := 0; i < len(parts[0].Files); i++ {
		first := parts[0].Files[i]
		model := PrinterModel(first.ProjectFile)
		files := []File{first}
		for _, part := range parts[1:] {
			for _, f := range part.Files {
				if SameModel(PrinterModel(f.ProjectFile), model) {
					files = append(files, f)
					break
				}
			}
		}
		if len(files) != len(parts) {
			continue
		}
		var set []int
		if set, err = m.addMix(ctx, p, model, parts, files, each); err != nil {
			break
		}
		made++
		if !slices.Equal(set, each) && made > 1 {
			i = -1 // a smaller plate takes a smaller set: the same for all models
		}
		each = set
	}
	if err == nil && made == 0 {
		err = fmt.Errorf("%w: they have no slicer project for the same printer model", ErrCombine)
	}
	if err != nil {
		if derr := m.Delete(context.WithoutCancel(ctx), p.ID, store.DeletedByHand); derr != nil {
			m.log.Warn("mixed project not removed", "project", p.Code, "err", derr)
		}
		return nil, err
	}
	return p, nil
}

// addMix writes the slicer project for one printer model into the project p.
// each is the set wanted; the one that fits on the plate is returned.
func (m *Manager) addMix(ctx context.Context, p *store.Project, model string, parts []MixPart, files []File, each []int) ([]int, error) {
	kinds := make([]KindSource, len(parts))
	app := ""
	for i, f := range files {
		meta := MetaOf(f.ProjectFile)
		if meta.Mix != nil {
			return nil, fmt.Errorf("%w: %s holds several kinds already", ErrCombine, parts[i].Name)
		}
		if err := oneProduct(meta); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrCombine, parts[i].Name, err)
		}
		if i == 0 {
			app = meta.App
		} else if m.SlicerFor(meta.App, model) != m.SlicerFor(app, model) {
			return nil, fmt.Errorf("%w: %s and %s were made in different slicers", ErrCombine, parts[0].Name, parts[i].Name)
		}
		st, _, one := m.Estimate(f.ProjectFile, "")
		if st == nil || st.State != "done" || one == nil || len(one.Plates) != 1 {
			if st != nil && st.Error != "" {
				return nil, fmt.Errorf("%w: %s could not be sliced: %s", ErrCombine, parts[i].Name, st.Error)
			}
			return nil, fmt.Errorf("%s: %w", parts[i].Name, ErrNotSliced)
		}
		owner, err := m.store.GetProject(ctx, f.ProjectID)
		if err != nil {
			return nil, err
		}
		kinds[i] = KindSource{Name: parts[i].Name, File: filepath.Join(m.Dir(owner), filepath.FromSlash(f.Path))}
		for _, fl := range one.Plates[0].Filaments {
			if fl.UsedG > 0 || fl.UsedM > 0 {
				g := fl.UsedG
				if g <= 0 { // no density in the project
					g = fl.UsedM * store.GramsPerMetre(fl.Type)
				}
				kinds[i].Used, kinds[i].Grams = append(kinds[i].Used, fl.Slot), append(kinds[i].Grams, g)
			}
		}
	}
	for i := range kinds {
		kinds[i].Each = each[i]
	}
	use, flush := m.SlicerFor(app, model), ""
	if use == "bambu" && m.slicing.paths.BambuStudio != "" {
		flush = filepath.Join(filepath.Dir(m.slicing.paths.BambuStudio), "resources", "flush")
	}
	dir := filepath.Join(m.Dir(p), farmDir, "layout")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(dir, "mix-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	in, laid, out := filepath.Join(tmp, "in.3mf"), filepath.Join(tmp, "laid.3mf"), filepath.Join(tmp, "out.3mf")
	mix, err := Combine(kinds, flush, in)
	if err != nil {
		return nil, err
	}
	// The set must fit on the plate once: else the shares are made smaller.
	for {
		fits := false
		if mix.Objects(each) <= maxLayoutObjects {
			if fits, _, err = m.arrangeCopies(ctx, use, in, laid, 1, each); err != nil {
				return nil, err
			}
		}
		if fits {
			break
		}
		less := smallerSet(each)
		if less == nil {
			return nil, fmt.Errorf("%w: one of each does not fit on the plate of %s", ErrCombine, model)
		}
		each = less
	}
	for i := range mix.Kinds {
		mix.Kinds[i].Each = each[i]
	}
	// The project itself holds one of each: what it is sliced and shown as.
	if mix.SetSize() > len(each) {
		if fits, _, err := m.arrangeCopies(ctx, use, in, laid, 1, onesOf(len(each))); err != nil || !fits {
			return nil, errors.Join(ErrCombine, err)
		}
	}
	about, err := json.Marshal(mix)
	if err != nil {
		return nil, err
	}
	if err := rewriteZip(laid, out, map[string][]byte{mixFile: about}); err != nil {
		return nil, err
	}
	r, err := os.Open(out)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	_, err = m.Upload(ctx, p, "mix_"+strings.ToUpper(modelCode(model))+".3mf", r, true)
	return each, err
}

func onesOf(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = 1
	}
	return out
}

// setOf is a small set with about the shares of the amounts: the exact ones
// when the set stays small, else rounded, at least one of each.
func setOf(amounts []int) []int {
	least, div := math.MaxInt, 0
	for _, a := range amounts {
		a = max(1, a)
		least = min(least, a)
		for b := a; b != 0; {
			div, b = b, div%b
		}
	}
	exact, near, sum := make([]int, len(amounts)), make([]int, len(amounts)), 0
	for i, a := range amounts {
		a = max(1, a)
		exact[i], near[i] = a/div, max(1, int(math.Round(float64(a)/float64(least))))
		sum += exact[i]
	}
	if sum <= 3*len(amounts) {
		return exact
	}
	return near
}

// smallerSet halves the shares of a set; nil when it is one of each.
func smallerSet(each []int) []int {
	out, changed := make([]int, len(each)), false
	for i, n := range each {
		out[i] = (n + 1) / 2
		changed = changed || out[i] != n
	}
	if !changed {
		return nil
	}
	return out
}

// mixLayout finds how many whole sets of a combined project fit (see
// findLayout). Layout then counts sets: Max of them, and the times of one set
// and of the full plate.
func (m *Manager) mixLayout(ctx context.Context, p *store.Project, f store.ProjectFile, mix *Mix, ch Changes, tmp string, l *Layout) error {
	in := filepath.Join(tmp, "in.3mf")
	if err := Prepare(filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)), in, ch); err != nil {
		return err
	}
	try := func(n int) (bool, int, error) {
		fits, _, err := m.arrangeCopies(ctx, l.Slicer, in, filepath.Join(tmp, "out.3mf"), 1, mix.Counts(n))
		return fits, n / 2, err
	}
	if ok, _, err := try(1); err != nil || !ok {
		if err == nil {
			err = fmt.Errorf("%w: a set of the kinds does not fit on the plate", ErrCombine)
		}
		return err
	}
	n, err := mostCopies(max(1, min(maxLayoutCopies, maxLayoutObjects/max(1, mix.Objects(mix.Counts(1))))), try)
	if err != nil {
		return err
	}
	sliced := func(n int) (*Meta, error) {
		ch.Counts = mix.Counts(n)
		work, _, res, _, err := m.slice(ctx, p, f, "layout", ch)
		defer os.RemoveAll(work)
		if err != nil {
			m.log.Info("layout: the slicer refused the plate", "project", p.Code, "sets", n, "err", err, "log", res.Log)
			return nil, err
		}
		_, meta, err := readOutputs(work, f)
		return meta, err
	}
	full, err := sliced(n)
	for tries := 0; err != nil && n > 1 && tries < 4 && ctx.Err() == nil; tries++ {
		n--
		full, err = sliced(n)
	}
	if err != nil {
		return err
	}
	one := full
	if n > 1 {
		if one, err = sliced(1); err != nil {
			return err
		}
	}
	l.Max, l.TimeS1, l.WeightG1, l.TimeSMax, l.WeightGMax = n, one.TimeS, one.WeightG, full.TimeS, full.WeightG
	return nil
}
