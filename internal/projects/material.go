package projects

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/store"
)

// A project is printed with another material than its own (PETG loaded, the
// project made for PLA) by slicing it again with the filament preset of the
// loaded material. It goes the same way as a switch to another printer model
// (switchSettings); for the project's own model the printer and process
// settings stay as they are and only the filaments change.

// Loaded is the material in a printer slot as the printer reports it.
type Loaded struct {
	Type  string // PLA, PETG, ...
	Brand string // sub brand, e.g. "PETG HF", "PLA Glow"
	// Name is the system filament preset the printer's filament id stands
	// for, without its "@..." part ("Bambu PLA Pure"; see FilamentName).
	Name string
}

// UseFilamentIDs gives the filament ids of the slicer's system presets (see
// presets.FilamentIDs).
func (m *Manager) UseFilamentIDs(ids map[string]string) { m.filamentIDs = ids }

// FilamentName is the system filament preset (without its "@..." part) a
// printer's filament id stands for, "" when unknown.
func (m *Manager) FilamentName(id string) string { return m.filamentIDs[strings.TrimSpace(id)] }

// SpoolPreset is the filament preset of exactly the spool loaded, for a
// printer preset: the one of the printer's filament id, else the one named
// after the spool's sub brand ("Bambu PETG HF"). It does not guess from the
// material alone (see FilamentFor).
func SpoolPreset(ps PresetSource, machine string, l Loaded) (presets.Preset, bool) {
	if ps == nil {
		return presets.Preset{}, false
	}
	var fils []presets.Preset
	for _, p := range ps.All(presets.Filament) {
		if !p.User && p.Compatible(machine) {
			fils = append(fils, p)
		}
	}
	if n := strings.TrimSpace(l.Name); n != "" {
		for _, p := range fils {
			if strings.EqualFold(baseName(p.Name), n) {
				return p, true
			}
		}
	}
	if b := strings.TrimSpace(l.Brand); b != "" && strings.TrimSpace(l.Type) != "" {
		for _, want := range []string{b, "Bambu " + b} {
			for _, p := range fils {
				if strings.EqualFold(baseName(p.Name), want) && sameType(p.String("filament_type"), l.Type) {
					return p, true
				}
			}
		}
	}
	return presets.Preset{}, false
}

// FilamentFor picks the filament preset for a loaded material on a printer
// preset: the spool's own (SpoolPreset), else a preset of the same material
// (a maker's one before a generic one).
func FilamentFor(ps PresetSource, machine string, l Loaded) (presets.Preset, bool) {
	if p, ok := SpoolPreset(ps, machine, l); ok {
		return p, true
	}
	if ps == nil || strings.TrimSpace(l.Type) == "" {
		return presets.Preset{}, false
	}
	var same []presets.Preset
	for _, p := range ps.All(presets.Filament) {
		if !p.User && p.Compatible(machine) && sameType(p.String("filament_type"), l.Type) {
			same = append(same, p)
		}
	}
	// The printer maker's own presets made for this printer first, then
	// generic ones; support materials last.
	maker := strings.ToLower(machine)
	if i := strings.IndexByte(maker, ' '); i > 0 {
		maker = maker[:i] // "bambu", "creality"
	}
	rank := func(p presets.Preset) int {
		n := strings.ToLower(baseName(p.Name))
		r := 0
		if !strings.HasPrefix(strings.ToLower(p.String("filament_vendor")), maker) {
			r += 10
		}
		if len(p.List("compatible_printers")) == 0 {
			r += 5 // a preset for any printer
		}
		switch {
		case strings.Contains(n, "support"):
			r += 3
		case strings.HasPrefix(n, "generic"):
			r += 2
		case !strings.Contains(n, "basic") && !strings.HasPrefix(n, "cr-"):
			r++
		}
		return r
	}
	sort.SliceStable(same, func(i, j int) bool {
		if ri, rj := rank(same[i]), rank(same[j]); ri != rj {
			return ri < rj
		}
		return len(same[i].Name) < len(same[j].Name)
	})
	if len(same) == 0 {
		return presets.Preset{}, false
	}
	return same[0], true
}

// SameFilament tells whether filament n (1-based) of a project is the
// filament preset name (without its "@..." part): its own preset or the
// system preset it comes from.
func SameFilament(m Meta, n int, name string) bool {
	if n < 1 || n > len(m.Filaments) || name == "" {
		return false
	}
	if strings.EqualFold(baseName(m.Filaments[n-1].Profile), name) {
		return true
	}
	return n < len(m.ProfileParents) && strings.EqualFold(baseName(m.ProfileParents[n]), name)
}

// MaterialSwitch is the switch that prints the project on a printer model
// with other filaments (SetMaterial). On the project's own model the printer
// and process settings of the project stay; another model is switched to as
// usual (a locked variant never gets here: it cannot be sliced for it).
func (m *Manager) MaterialSwitch(f store.ProjectFile, model string) Switch {
	var meta Meta
	_ = json.Unmarshal(f.Meta, &meta)
	if model == "" || SameModel(meta.PrinterModel, model) {
		sw := m.planSwitch(f, meta.PrinterModel, false)
		sw.keep = true
		// The project's own layout and nozzles stay as its maker set them,
		// unless the nozzles do not reach it (Place).
		sw.own, sw.shifted, sw.Nozzle = true, false, 0
		if sw.OK() && sw.areas != nil {
			var prefer []int
			if m.amsNozzles != nil {
				prefer = m.amsNozzles(meta.PrinterModel)
			}
			if err := sw.Place(nil, prefer); err != nil {
				return sw.fail("does_not_fit", "%v", err)
			}
		}
		return sw
	}
	return m.planSwitch(f, model, false)
}

// SetMaterial prints filament n (1-based, as numbered in the project) with
// the preset p.
func (s *Switch) SetMaterial(n int, p presets.Preset) error {
	if n < 1 || n > len(s.filaments) {
		return fmt.Errorf("the project has no filament %d", n)
	}
	s.filaments[n-1] = p
	s.Filaments[n-1] = p.Name
	if s.changed == nil {
		s.changed = map[int]bool{}
	}
	s.changed[n-1] = true
	s.Materials = append(s.Materials, n)
	sort.Ints(s.Materials)
	return nil
}
