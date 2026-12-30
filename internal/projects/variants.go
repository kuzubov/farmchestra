package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/kuzubov/farmchestra/internal/store"
)

// A variant of a product (e.g. one size of a cutter set) is a sub-folder of
// slicer/: slicer/50mm/letters_h2s.3mf, slicer/50mm/letters_k2.3mf. Files right
// in slicer/ belong to the default variant "". Photos of a variant (what it
// looks like printed) are kept in its folder too: slicer/50mm/photo.jpg.
// Models, shared photos and other files are shared.

// variantDirs are the folders whose sub-folders are variants.
var variantDirs = []string{"slicer"}

// Variant errors.
var (
	ErrVariantName     = errors.New("bad variant name")
	ErrVariantExists   = errors.New("a variant with this name already exists")
	ErrVariantNotFound = errors.New("variant not found")
)

// VariantOf returns the variant of a project file by its path ("" = default).
func VariantOf(rel string) string {
	parts := strings.Split(rel, "/")
	if len(parts) >= 3 && parts[0] == "slicer" {
		return parts[1]
	}
	return ""
}

// VariantName makes a variant name safe as a folder name: ASCII (Cyrillic is
// spelled in Latin), no characters Windows forbids; case and spaces are kept.
func VariantName(name string) (string, error) {
	var b strings.Builder
	for _, r := range strings.Join(strings.Fields(name), " ") {
		if t, ok := translit[unicode.ToLower(r)]; ok {
			if unicode.IsUpper(r) && t != "" {
				t = strings.ToUpper(t[:1]) + t[1:]
			}
			b.WriteString(t)
			continue
		}
		if r > unicode.MaxASCII {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	n, err := CleanName(b.String())
	if err != nil || len(n) > 80 {
		return "", ErrVariantName
	}
	return n, nil
}

// PlateInfo is one plate of a slicer project.
type PlateInfo struct {
	Index   int     `json:"index"`
	Name    string  `json:"name,omitempty"` // the plate's name in the slicer
	Pieces  int     `json:"pieces"`         // objects on the plate, 0 = unknown
	TimeS   int     `json:"time_s,omitempty"`
	WeightG float64 `json:"weight_g,omitempty"`
	// Changes is how often the print switches filament (0 until sliced).
	Changes int `json:"changes,omitempty"`
	// Grams is what each filament of the file takes on this plate (0 until
	// sliced; filaments the plate does not use are left out).
	Grams []FilamentGrams `json:"grams,omitempty"`
}

// FilamentGrams is the weight one filament of the file takes.
type FilamentGrams struct {
	Slot  int     `json:"slot"` // 1-based filament number in the slicer
	UsedG float64 `json:"used_g"`
}

func gramsOf(fs []Filament) []FilamentGrams {
	var out []FilamentGrams
	for _, f := range fs {
		if f.UsedG > 0 && f.Slot > 0 {
			out = append(out, FilamentGrams{Slot: f.Slot, UsedG: f.UsedG})
		}
	}
	return out
}

// VariantModel sums up the slicer projects of a variant for one printer model.
type VariantModel struct {
	Model   string      `json:"model"`
	Files   int         `json:"files"`
	Plates  []PlateInfo `json:"plates"`
	TimeS   int         `json:"time_s"`   // 0 until sliced
	WeightG float64     `json:"weight_g"` // 0 until sliced
	Changes int         `json:"changes"`  // filament changes, 0 until sliced
	// From is set when the model prints the project of another model,
	// switched to it (Switch: the presets used, or why it cannot be).
	From   string  `json:"from,omitempty"`
	Switch *Switch `json:"switch,omitempty"`
	// State is the background slicing for this model (queued, slicing, done,
	// failed, no_slicer, cannot).
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
	// Colours: the check of the filaments per layer (Bambu Studio slicing).
	Colours *ColourCheck `json:"colours,omitempty"`
}

// Variant is one variant of a product with what can be printed.
type Variant struct {
	Name   string         `json:"name"`   // "" = default (files right in slicer/)
	Files  int            `json:"files"`  // slicer projects
	Photos int            `json:"photos"` // own photos of the variant (not the rendered preview)
	Models []VariantModel `json:"models"`
	// Cover is the file shown as the variant's picture (0 = none), see CoverOf.
	Cover int64 `json:"cover,omitempty"`
	// Params is what a sending program made the variant with (ParamsFile), nil = none.
	Params json.RawMessage `json:"params,omitempty"`
	// LockModel: printed only on the model its project is made for.
	LockModel bool `json:"lock_model"`
}

// Variants lists the variants of a project: every sub-folder of slicer/ (also
// empty ones) and the default variant when it has slicer projects.
func (m *Manager) Variants(p *store.Project, files []File) []Variant {
	byName := map[string]*Variant{}
	get := func(name string) *Variant {
		v := byName[name]
		if v == nil {
			v = &Variant{Name: name, Models: []VariantModel{}}
			byName[name] = v
		}
		return v
	}
	for _, d := range variantDirs {
		entries, _ := os.ReadDir(filepath.Join(m.Dir(p), d))
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				get(e.Name())
			}
		}
	}
	models := map[string]map[string]*VariantModel{}
	all := make([]store.ProjectFile, 0, len(files))
	for _, f := range files {
		all = append(all, f.ProjectFile)
		if f.Kind == FileImage && f.Variant != "" && !IsRender(f.ProjectFile) {
			get(f.Variant).Photos++
		}
		if f.Kind != FileSlicer {
			continue
		}
		v := get(f.Variant)
		v.Files++
		if !Printable(f.ProjectFile) {
			continue
		}
		model := PrinterModel(f.ProjectFile)
		if models[v.Name] == nil {
			models[v.Name] = map[string]*VariantModel{}
		}
		vm := models[v.Name][model]
		if vm == nil {
			vm = &VariantModel{Model: model, Plates: []PlateInfo{}}
			models[v.Name][model] = vm
		}
		vm.Files++
		if f.Slice != nil {
			vm.State, vm.Error, vm.Colours, vm.Switch = f.Slice.State, f.Slice.Error, f.Slice.Colours, f.Slice.Switch
		}
		meta := f.Estimate
		if meta == nil {
			var pm Meta
			_ = json.Unmarshal(f.Meta, &pm)
			meta = &pm
		}
		addPlates(vm, platesOf(*meta))
	}
	// The other farm models print a variant's project switched to them.
	for _, f := range files {
		if f.Kind != FileSlicer || !Printable(f.ProjectFile) {
			continue
		}
		for _, ms := range f.Models {
			byModel := models[f.Variant]
			var have *VariantModel
			for key, vm := range byModel {
				if SameModel(key, ms.Model) {
					have = vm
				}
			}
			if have != nil && (have.From == "" || have.Switch == nil || have.Switch.OK()) {
				continue // its own project, or switched from an earlier one
			}
			vm := &VariantModel{Model: ms.Model, From: PrinterModel(f.ProjectFile), Plates: []PlateInfo{}}
			if ms.Slice != nil {
				vm.Switch, vm.State, vm.Error, vm.Colours = ms.Slice.Switch, ms.Slice.State, ms.Slice.Error, ms.Slice.Colours
			}
			if have != nil && (vm.Switch == nil || !vm.Switch.OK()) {
				continue
			}
			meta := ms.Estimate
			if meta == nil {
				var pm Meta
				_ = json.Unmarshal(f.Meta, &pm)
				meta = &pm
			}
			addPlates(vm, platesOf(*meta))
			byModel[ms.Model] = vm
		}
	}
	out := make([]Variant, 0, len(byName))
	for name, v := range byName {
		for _, vm := range models[name] {
			v.Models = append(v.Models, *vm)
		}
		sort.Slice(v.Models, func(i, j int) bool { return v.Models[i].Model < v.Models[j].Model })
		v.Cover = CoverOf(*p, all, name)
		v.LockModel = m.variantLocked(p, name)
		if b, err := os.ReadFile(filepath.Join(m.Dir(p), "slicer", name, ParamsFile)); err == nil && json.Valid(b) {
			v.Params = b
		}
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return lessNatural(out[i].Name, out[j].Name) })
	return out
}

func addPlates(vm *VariantModel, plates []PlateInfo) {
	for _, pl := range plates {
		vm.Plates = append(vm.Plates, pl)
		vm.TimeS += pl.TimeS
		vm.WeightG += pl.WeightG
		vm.Changes += pl.Changes
	}
}

// PlatesOf lists the plates of a slicer project from its metadata.
func PlatesOf(meta Meta) []PlateInfo { return platesOf(meta) }

// PlateName is the name a plate has in the slicer project ("" = none).
func PlateName(meta Meta, index int) string {
	for _, p := range meta.Plates {
		if p.Index == index {
			return strings.TrimSpace(p.Name)
		}
	}
	return ""
}

// MetaOf is the metadata the catalog read from a file (zero when none).
func MetaOf(f store.ProjectFile) Meta {
	var m Meta
	_ = json.Unmarshal(f.Meta, &m)
	return m
}

// platesOf lists the plates of a slicer project (its own data) or of what it
// was sliced into (an estimate: only the plates with something on them).
func platesOf(meta Meta) []PlateInfo {
	byIndex := map[int]Plate{}
	for _, p := range meta.Plates {
		byIndex[p.Index] = p
	}
	indexes := meta.GcodePlates
	if len(indexes) == 0 {
		for _, p := range meta.Plates {
			indexes = append(indexes, p.Index)
		}
	}
	if len(indexes) == 0 {
		indexes = []int{1}
	}
	out := make([]PlateInfo, 0, len(indexes))
	for _, i := range indexes {
		p, ok := byIndex[i]
		info := PlateInfo{Index: i, Name: strings.TrimSpace(p.Name), Pieces: len(p.Objects), TimeS: p.TimeS, WeightG: p.WeightG,
			Changes: p.FilamentChanges, Grams: gramsOf(p.Filaments)}
		if !ok && len(indexes) == 1 {
			info.TimeS, info.WeightG, info.Changes = meta.TimeS, meta.WeightG, meta.FilamentChanges
			info.Grams = gramsOf(meta.Filaments)
		}
		out = append(out, info)
	}
	return out
}

// lessNatural sorts "" first and numbers inside names by value: 30mm < 100mm.
func lessNatural(a, b string) bool {
	if a == "" || b == "" {
		return a == "" && b != ""
	}
	ka, kb := naturalKey(a), naturalKey(b)
	if ka != kb {
		return ka < kb
	}
	return a < b
}

func naturalKey(s string) string {
	var b strings.Builder
	digits := ""
	flush := func() {
		if digits != "" {
			b.WriteString(fmt.Sprintf("%012s", digits))
			digits = ""
		}
	}
	for _, r := range strings.ToLower(s) {
		if r >= '0' && r <= '9' {
			digits += string(r)
			continue
		}
		flush()
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

func (m *Manager) variantExists(p *store.Project, name string) bool {
	for _, d := range variantDirs {
		if info, err := os.Stat(filepath.Join(m.Dir(p), d, name)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// CreateVariant makes the folders of a new variant and returns its name.
func (m *Manager) CreateVariant(ctx context.Context, p *store.Project, name string) (string, error) {
	name, err := VariantName(name)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.variantExists(p, name) {
		return "", ErrVariantExists
	}
	for _, d := range variantDirs {
		if err := os.MkdirAll(filepath.Join(m.Dir(p), d, name), 0o755); err != nil {
			return "", err
		}
	}
	_ = m.store.TouchProject(ctx, p.ID)
	return name, nil
}

// RenameVariant renames the folders of a variant. Its files get new records
// (their paths change), so the counts of the current run start over for them.
func (m *Manager) RenameVariant(ctx context.Context, p *store.Project, from, to string) (string, error) {
	to, err := VariantName(to)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if from == "" || !m.variantExists(p, from) {
		return "", ErrVariantNotFound
	}
	if to == from {
		return to, nil
	}
	if !strings.EqualFold(to, from) && m.variantExists(p, to) {
		return "", ErrVariantExists
	}
	for _, d := range variantDirs {
		src, dst := filepath.Join(m.Dir(p), d, from), filepath.Join(m.Dir(p), d, to)
		if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			return "", fmt.Errorf("cannot rename the folder (is a file of it open?): %w", err)
		}
	}
	if _, err := m.sync(ctx, p); err != nil {
		return "", err
	}
	return to, nil
}

// DeleteVariant removes the folders of a variant with all files in them.
func (m *Manager) DeleteVariant(ctx context.Context, p *store.Project, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name == "" || !m.variantExists(p, name) {
		return ErrVariantNotFound
	}
	for _, d := range variantDirs {
		if err := os.RemoveAll(filepath.Join(m.Dir(p), d, name)); err != nil {
			return fmt.Errorf("cannot delete the folder (is a file of it open?): %w", err)
		}
	}
	_, err := m.sync(ctx, p)
	return err
}

// variantPath is where an uploaded file of a kind goes: slicer projects and
// photos into the variant's folder, everything else into the shared one.
func variantPath(kind, variant, name string) string {
	dir := kindDir[kind]
	if variant != "" && kind == FileImage {
		dir = kindDir[FileSlicer]
	}
	if variant != "" && (kind == FileSlicer || kind == FileImage) {
		dir = path.Join(dir, variant)
	}
	return dir + "/" + name
}

// Plates lists the plates of a slicer project: from its slicing when it is
// sliced (only the plates with something on them), else from the project.
func (m *Manager) Plates(f File) []PlateInfo {
	meta := f.Estimate
	if meta == nil {
		var pm Meta
		_ = json.Unmarshal(f.Meta, &pm)
		meta = &pm
	}
	return platesOf(*meta)
}

// variantFile keeps the farm's settings of a variant in its folder (hidden:
// the catalog skips names that start with a dot).
const variantFile = ".variant.json"

// VariantSettings are the farm's settings of a variant.
type VariantSettings struct {
	// LockModel: print only on the printer model the slicer project is made
	// for, never switched to another one.
	LockModel bool `json:"lock_model"`
}

func (m *Manager) variantSettingsPath(p *store.Project, variant string) string {
	return filepath.Join(m.Dir(p), "slicer", variant, variantFile)
}

// VariantSettings reads the settings of a variant (zero when none).
func (m *Manager) VariantSettings(p *store.Project, variant string) VariantSettings {
	var vs VariantSettings
	if b, err := os.ReadFile(m.variantSettingsPath(p, variant)); err == nil {
		_ = json.Unmarshal(b, &vs)
	}
	return vs
}

func (m *Manager) variantLocked(p *store.Project, variant string) bool {
	return m.VariantSettings(p, variant).LockModel
}

// SetVariantSettings stores the settings of a variant (its folder must exist,
// except for the main variant) and makes the catalog look again.
func (m *Manager) SetVariantSettings(ctx context.Context, p *store.Project, variant string, vs VariantSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if variant != "" && !m.variantExists(p, variant) {
		return ErrVariantNotFound
	}
	path := m.variantSettingsPath(p, variant)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(vs, "", "  ")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return err
	}
	_ = m.store.TouchProject(ctx, p.ID)
	return nil
}
