package projects

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/presets"
)

// A slicer project made for one printer model can be printed on another one:
// before slicing, the farm switches it to the other printer the way the
// slicer does when a person picks another printer - the settings become those
// of the other printer's presets (printer, process, filaments), with the
// settings the person changed over the presets kept, and the objects keep
// their place on every plate (see shiftLayout). The presets come from the
// slicer through the Orca plugin (package presets).

// PresetSource gives the stored slicer presets.
type PresetSource interface {
	All(typ string) []presets.Preset
	Stamp() time.Time
}

// Switch is how a slicer project is (or is not) switched to a printer model.
type Switch struct {
	Model   string `json:"model"`             // the printer model switched to
	From    string `json:"from"`              // the model of the project
	Machine string `json:"machine,omitempty"` // printer preset used
	Process string `json:"process,omitempty"` // process preset used
	// ProcessFrom is the project's process when another one had to be taken
	// (the printer has no preset of that name).
	ProcessFrom string   `json:"process_from,omitempty"`
	Filaments   []string `json:"filaments,omitempty"` // filament presets, one per filament of the project
	// Problem is why the project cannot be switched ("" = it can):
	// no_presets, nozzles, no_process, no_filament, does_not_fit, locked.
	Problem string `json:"problem,omitempty"`
	Text    string `json:"text,omitempty"` // the reason for a person
	// Materials are the filaments (1-based) printed with another material
	// than the project's (SetMaterial).
	Materials []int `json:"materials,omitempty"`
	// Nozzle is set when the plates fit only where one nozzle of a two-nozzle
	// printer reaches (H2D): the logical extruder (1-based) every filament
	// goes through. 0 = no limit. At a print the nozzles of the loaded slots
	// decide (Place); this is the choice for the background slicing.
	Nozzle int `json:"nozzle,omitempty"`

	machine   presets.Preset
	process   presets.Preset
	filaments []presets.Preset
	bed       Box // printable area of the printer switched to
	// shifted: dx, dy move the layout (and wipe towers) from the project's bed;
	// set when the nozzles do not reach the whole bed, else the layout is centred.
	shifted bool
	dx, dy  float64
	// Two nozzles that do not reach the whole bed (H2D): the part each one
	// reaches (by logical extruder), what each plate takes on the bed of the
	// project (from), the build height and the printer's physical_extruder_map.
	areas    []Box
	plates   []Box
	from     Box
	height   float64
	physical []int
	// keep: the project's own printer model, its printer and process
	// settings stay (only filaments change).
	keep bool
	// own: the project stays on its own printer model; its layout stays where
	// the nozzles reach it and moves only as far as they need (Place).
	own bool
	// changed are the filaments (0-based) given another material.
	changed map[int]bool
}

// Place puts the plates where the nozzles reach, on a printer whose nozzles
// do not reach the whole bed (H2D); elsewhere it does nothing. used are the
// printer extruders the loaded slots feed (at a print): the plates go where
// all of them reach. Without them (background slicing) the plates go where
// both nozzles reach, else where one reaches, the nozzles in prefer (printer
// extruders with an AMS) first; when the plates fit only where one nozzle
// reaches, every filament goes through it (Nozzle).
func (s *Switch) Place(used, prefer []int) error {
	s.shifted, s.Nozzle = false, 0
	if s.areas == nil {
		return nil
	}
	logical := func(e int) int { return LogicalExtruder(s.physical, e) }
	try := func(nozzles []int) bool {
		var area []Box
		for _, n := range nozzles {
			if n < 1 || n > len(s.areas) {
				return false
			}
			area = append(area, s.areas[n-1])
		}
		c, ok := commonArea(area)
		if !ok {
			c = area[0]
		}
		want, wantY := centreShift(s.from, c)
		if s.own {
			want, wantY = centreShift(s.from, s.bed)
		}
		dx, dy, ok := fitShiftNear(s.plates, c, s.height, want, wantY)
		if !ok {
			return false
		}
		s.shifted, s.dx, s.dy = true, dx, dy
		if len(nozzles) == 1 {
			s.Nozzle = nozzles[0]
		}
		return true
	}
	if len(used) > 0 {
		var ls []int
		for _, e := range used {
			l := logical(e)
			if l == 0 {
				return fmt.Errorf("%s has no nozzle %d", s.Model, e)
			}
			ls = append(ls, l)
		}
		if try(ls) {
			return nil
		}
		if len(ls) > 1 {
			return fmt.Errorf("the plates do not fit where both nozzles of %s reach: load all filaments in slots of one nozzle", s.Model)
		}
		return fmt.Errorf("the plates do not fit where nozzle %d of %s reaches (%s x %s mm)", used[0], s.Model, mm(s.areas[ls[0]-1].W()), mm(s.areas[ls[0]-1].H()))
	}
	all := make([]int, len(s.areas))
	for i := range all {
		all[i] = i + 1
	}
	var order []int
	for _, e := range prefer {
		if l := logical(e); l > 0 {
			order = append(order, l)
		}
	}
	// A project on its own model keeps its maker's nozzles where both reach it.
	if s.own && try(all) {
		return nil
	}
	// With an AMS on one nozzle only, the print goes through that nozzle.
	if len(order) == 1 && try(order) {
		return nil
	}
	if try(all) {
		return nil
	}
	for _, l := range append(order, all...) {
		if try([]int{l}) {
			return nil
		}
	}
	return fmt.Errorf("the plates do not fit where one nozzle of %s reaches (%s x %s mm)", s.Model, mm(s.areas[0].W()), mm(s.areas[0].H()))
}

// layoutShift is how far the objects move from the project's bed from.
func (s Switch) layoutShift(from Box) (float64, float64) {
	if s.shifted {
		return s.dx, s.dy
	}
	return centreShift(from, s.bed)
}

// OK tells whether the project can be switched.
func (s Switch) OK() bool { return s.Problem == "" }

func (s Switch) fail(code, format string, a ...any) Switch {
	s.Problem, s.Text = code, fmt.Sprintf(format, a...)
	return s
}

// baseName is a preset name without its printer part: "0.20mm Standard @BBL
// H2D" -> "0.20mm Standard", "Bambu PLA Basic @BBL H2S 0.2 nozzle" -> "Bambu PLA Basic".
func baseName(name string) string {
	if i := strings.Index(name, " @"); i >= 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name)
}

// OwnFit tells, for a project on its own printer model, which plate stands
// outside the bed of the project ("" = every plate fits or nothing is known).
func OwnFit(m Meta) string {
	if m.Bed == nil {
		return ""
	}
	for _, p := range m.Plates {
		if p.Box != nil && !Fits(*p.Box, *m.Bed, *m.Bed, m.BuildHeight) {
			return fmt.Sprintf("Plate %d does not fit on %s (bed %s x %s mm, the plate needs %s x %s x %s mm, placed at x %s..%s, y %s..%s).",
				p.Index, m.PrinterModel, mm(m.Bed.W()), mm(m.Bed.H()), mm(p.Box.W()), mm(p.Box.H()), mm(p.Box.MaxZ),
				mm(p.Box.MinX), mm(p.Box.MaxX), mm(p.Box.MinY), mm(p.Box.MaxY))
		}
	}
	return ""
}

// ownMisfit is OwnFit as the state of a printer model a project cannot go to
// (nil = it fits).
func ownMisfit(m Meta) *Switch {
	text := OwnFit(m)
	if text == "" {
		return nil
	}
	return &Switch{Model: m.PrinterModel, From: m.PrinterModel, Problem: "does_not_fit", Text: text}
}

// PlanSwitch finds how a slicer project (its metadata) is switched to a
// printer model with the stored presets: which presets, and whether every
// plate fits on the printer.
func PlanSwitch(m Meta, model string, ps PresetSource) Switch {
	s := Switch{Model: model, From: m.PrinterModel}
	if ps == nil {
		return s.fail("no_presets", "The farm has no slicer presets: send them from OrcaSlicer (Send to farm).")
	}
	nozzle := m.Nozzle
	for _, n := range m.Nozzles {
		if n != nozzle {
			return s.fail("nozzles", "The project uses nozzles of different sizes: it prints only on %s.", m.PrinterModel)
		}
	}
	// The printer: its model with the project's nozzle size, a system preset first.
	var machines []presets.Preset
	for _, p := range ps.All(presets.Machine) {
		if !SameModel(p.String("printer_model"), model) {
			continue
		}
		same := len(p.List("nozzle_diameter")) > 0
		for _, d := range p.List("nozzle_diameter") {
			f, _ := strconv.ParseFloat(strings.TrimSpace(d), 64)
			same = same && math.Abs(f-nozzle) < 0.001
		}
		if same {
			machines = append(machines, p)
		}
	}
	if len(machines) == 0 {
		return s.fail("no_presets", "The farm has no OrcaSlicer printer preset for %s with a %s mm nozzle: send the presets from OrcaSlicer.",
			model, strconv.FormatFloat(nozzle, 'f', -1, 64))
	}
	sort.SliceStable(machines, func(i, j int) bool { return !machines[i].User && machines[j].User })
	s.machine = machines[0]
	s.Machine = s.machine.Name
	bed, ok := bedBox(s.machine.List("printable_area"))
	if !ok {
		return s.fail("no_presets", "The printer preset %s has no printable area.", s.Machine)
	}
	s.bed = bed

	// Every plate must fit.
	if m.Bed != nil {
		height := s.machine.Float("printable_height")
		for _, p := range m.Plates {
			if p.Box != nil && !Fits(*p.Box, *m.Bed, bed, height) {
				return s.fail("does_not_fit", "Plate %d does not fit on %s (bed %s x %s mm, the plate needs %s x %s x %s mm).",
					p.Index, model, mm(bed.W()), mm(bed.H()), mm(p.Box.W()), mm(p.Box.H()), mm(p.Box.MaxZ))
			}
		}
		// Two nozzles that do not reach the whole bed (H2D): see Place.
		if areas := nozzleAreas(s.machine.List("extruder_printable_area")); areas != nil {
			s.areas, s.from, s.height = areas, *m.Bed, height
			for _, v := range s.machine.List("physical_extruder_map") {
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					s.physical = append(s.physical, n)
				}
			}
			for _, p := range m.Plates {
				if b := p.Area(); b != nil {
					s.plates = append(s.plates, *b)
				}
			}
			if err := s.Place(nil, nil); err != nil {
				return s.fail("does_not_fit", "%v", err)
			}
		}
	}

	// The process: the same one for this printer, else the standard one of
	// the same layer height, else the nearest layer height.
	var procs []presets.Preset
	for _, p := range ps.All(presets.Process) {
		if p.Compatible(s.Machine) {
			procs = append(procs, p)
		}
	}
	want := []string{baseName(m.PrintProfile)}
	if len(m.ProfileParents) > 0 && m.ProfileParents[0] != "" {
		want = append(want, baseName(m.ProfileParents[0]))
	}
	for _, w := range want {
		for _, p := range procs {
			if !p.User && baseName(p.Name) == w {
				s.process = p
				break
			}
		}
		if s.process.Name != "" {
			break
		}
	}
	if s.process.Name == "" && len(procs) > 0 {
		best, bestScore := -1, math.Inf(1)
		for i, p := range procs {
			if p.User {
				continue
			}
			score := math.Abs(p.Float("layer_height")-m.LayerHeight) * 1000
			if !strings.Contains(strings.ToLower(baseName(p.Name)), "standard") {
				score += 0.5
			}
			if score < bestScore {
				best, bestScore = i, score
			}
		}
		if best >= 0 {
			s.process = procs[best]
			s.ProcessFrom = m.PrintProfile
		}
	}
	if s.process.Name == "" {
		return s.fail("no_process", "The farm has no OrcaSlicer process preset for %s: send the presets from OrcaSlicer.", s.Machine)
	}
	s.Process = s.process.Name

	// Every filament: the same one for this printer, else the generic one of its type.
	var fils []presets.Preset
	for _, p := range ps.All(presets.Filament) {
		if p.Compatible(s.Machine) {
			fils = append(fils, p)
		}
	}
	for i, f := range m.Filaments {
		names := []string{baseName(f.Profile)}
		if i+1 < len(m.ProfileParents) && m.ProfileParents[i+1] != "" {
			names = append(names, baseName(m.ProfileParents[i+1]))
		}
		names = append(names, "Generic "+f.Type)
		var pick *presets.Preset
		for _, n := range names {
			for j := range fils {
				if strings.EqualFold(baseName(fils[j].Name), n) && (pick == nil || pick.User && !fils[j].User) {
					pick = &fils[j]
				}
			}
			if pick != nil {
				break
			}
		}
		if pick == nil {
			for j := range fils {
				if !fils[j].User && sameType(fils[j].String("filament_type"), f.Type) {
					pick = &fils[j]
					break
				}
			}
		}
		if pick == nil {
			return s.fail("no_filament", "The farm has no OrcaSlicer filament preset of %s (%s) for %s: send the presets from OrcaSlicer.",
				f.Type, f.Profile, s.Machine)
		}
		s.filaments = append(s.filaments, *pick)
		s.Filaments = append(s.Filaments, pick.Name)
	}
	return s
}

func sameType(a, b string) bool {
	return a != "" && strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func mm(v float64) string { return strconv.FormatFloat(math.Round(v), 'f', -1, 64) }

// presetMetaKeys are preset keys that describe the preset, not the print.
var presetMetaKeys = map[string]bool{"name": true, "from": true, "type": true, "inherits": true, "include": true,
	"instantiation": true, "setting_id": true, "filament_id": true, "version": true, "is_custom_defined": true,
	"description": true, "compatible_printers": true, "compatible_printers_condition": true, "compatible_prints": true,
	"compatible_prints_condition": true, "renamed_from": true, "base_id": true, "user_id": true, "updated_time": true}

// perExtruderKeys are project settings with one value per extruder of the
// printer that the presets do not always carry.
var perExtruderKeys = []string{"extruder_nozzle_count", "extruder_nozzle_stats", "extruder_nozzle_stats_new",
	"extruder_nozzle_volume_type", "nozzle_volume_type", "flush_multiplier", "flush_multiplier_fast"}

// switchSettings makes the project_settings.config of a project switched to
// the printer of s: the project's settings, then every setting of the
// printer, process and filament presets (filament settings one block per
// filament), then the settings the person changed over the presets
// (different_settings_to_system: process and each filament; printer changes
// are dropped, they belong to the other printer).
func switchSettings(src []byte, s Switch) ([]byte, error) {
	var c map[string]any
	if err := json.Unmarshal(src, &c); err != nil {
		return nil, fmt.Errorf("project settings: %w", err)
	}
	out := make(map[string]any, len(c)+64)
	for k, v := range c {
		out[k] = v
	}
	put := func(p presets.Preset) {
		for k, raw := range p.Config {
			if presetMetaKeys[k] {
				continue
			}
			var v any
			if json.Unmarshal(raw, &v) == nil {
				out[k] = v
			}
		}
	}
	if !s.keep {
		put(s.machine)
		put(s.process)
	}

	nf := len(s.filaments)
	srcList := func(k string) []any { l, _ := c[k].([]any); return l }
	// Filament settings: the blocks of every filament one after the other.
	fkeys := map[string]bool{}
	for _, f := range s.filaments {
		for k := range f.Config {
			if !presetMetaKeys[k] {
				fkeys[k] = true
			}
		}
	}
	for k := range fkeys {
		var all []any
		for i, f := range s.filaments {
			if s.keep && !s.changed[i] {
				if own, ok := ownBlock(c, k, i, nf); ok {
					all = append(all, own...)
					continue
				}
			}
			if raw, ok := f.Config[k]; ok {
				var v any
				if json.Unmarshal(raw, &v) == nil {
					if l, ok := v.([]any); ok {
						all = append(all, l...)
					} else {
						all = append(all, v)
					}
					continue
				}
			}
			// This preset lacks it: the project's value of this filament.
			if l := srcList(k); len(l) == nf {
				all = append(all, l[i])
			} else if len(l) > 0 {
				all = append(all, l[min(i, len(l)-1)])
			} else {
				all = append(all, "")
			}
		}
		out[k] = all
	}

	// What the person changed: process settings, and each filament's own.
	diff := srcList("different_settings_to_system")
	keysOf := func(i int) []string {
		if i >= len(diff) {
			return nil
		}
		str, _ := diff[i].(string)
		var keys []string
		for _, k := range strings.Split(str, ";") {
			if k = strings.TrimSpace(k); k != "" {
				keys = append(keys, k)
			}
		}
		return keys
	}
	for _, k := range keysOf(0) {
		if v, ok := c[k]; ok {
			out[k] = fitLength(v, out[k])
		}
	}
	for i := 0; i < nf; i++ {
		if s.changed[i] {
			continue // the person's changes were for the project's material
		}
		for _, k := range keysOf(1 + i) {
			setFilamentValue(out, c, k, i, nf, s.filaments)
		}
	}

	// The names of the presets now in use.
	names := make([]any, nf)
	for i, f := range s.filaments {
		names[i] = f.Name
	}
	out["filament_settings_id"] = names
	if s.keep {
		return keepSettings(out, c, s)
	}
	out["printer_settings_id"] = s.machine.Name
	out["print_settings_id"] = s.process.Name
	out["printer_model"] = s.machine.String("printer_model")
	if l := s.process.List("compatible_printers"); len(l) > 0 {
		cp := make([]any, len(l))
		for i, v := range l {
			cp[i] = v
		}
		out["print_compatible_printers"] = cp
	}
	if g := srcList("inherits_group"); len(g) > 0 {
		empty := make([]any, len(g))
		for i := range empty {
			empty[i] = ""
		}
		out["inherits_group"] = empty
	}
	if len(diff) > 0 {
		d := append([]any{}, diff...)
		d[len(d)-1] = "" // the printer's own changes are dropped
		for i := range s.changed {
			if 1+i < len(d)-1 {
				d[1+i] = ""
			}
		}
		out["different_settings_to_system"] = d
	}

	// Settings sized by the number of extruders of the printer.
	ne := len(s.machine.List("nozzle_diameter"))
	if ne < 1 {
		ne = 1
	}
	for _, k := range perExtruderKeys {
		if _, inPreset := s.machine.Config[k]; inPreset {
			continue
		}
		if l, ok := out[k].([]any); ok && len(l) > 0 && len(l) != ne {
			out[k] = resize(l, ne)
		}
	}
	if _, inPreset := s.machine.Config["extruder_nozzle_diameter"]; !inPreset {
		if _, ok := out["extruder_nozzle_diameter"]; ok {
			out["extruder_nozzle_diameter"] = toAny(s.machine.List("nozzle_diameter"))
		}
	}
	if l, ok := out["flush_volumes_matrix"].([]any); ok && nf > 0 && len(l) >= nf*nf && len(l) != nf*nf*ne {
		block := l[:nf*nf]
		var m []any
		for i := 0; i < ne; i++ {
			m = append(m, block...)
		}
		out["flush_volumes_matrix"] = m
	}
	if l, ok := out["filament_map"].([]any); ok {
		for i, v := range l {
			n, _ := strconv.Atoi(fmt.Sprint(v))
			if n < 1 || n > ne {
				l[i] = "1"
			}
		}
	}
	if _, ok := c["filament_self_index"]; ok {
		var idx []any
		for i, f := range s.filaments {
			n := len(f.List("filament_extruder_variant"))
			if n == 0 {
				n = 1
			}
			for j := 0; j < n; j++ {
				idx = append(idx, strconv.Itoa(i+1))
			}
		}
		out["filament_self_index"] = idx
	}
	// The wipe tower of every plate moves with the objects (see shiftLayout).
	dx, dy := 0.0, 0.0
	if m := bedOf(c); m != nil {
		dx, dy = s.layoutShift(*m)
	}
	shiftTowers(out, dx, dy, s.bed)

	return json.MarshalIndent(out, "", "    ")
}

// shiftTowers moves the wipe tower of every plate in project settings c by
// dx, dy, kept on the bed.
func shiftTowers(c map[string]any, dx, dy float64, bed Box) {
	move := func(k string, d, lo, hi float64) {
		l, ok := c[k].([]any)
		if !ok || d == 0 {
			return
		}
		nl := make([]any, len(l))
		for i, v := range l {
			f, err := strconv.ParseFloat(fmt.Sprint(v), 64)
			if err != nil {
				nl[i] = v
				continue
			}
			nl[i] = strconv.FormatFloat(math.Max(lo, math.Min(hi, f+d)), 'f', 3, 64)
		}
		c[k] = nl
	}
	move("wipe_tower_x", dx, bed.MinX+5, bed.MaxX-45)
	move("wipe_tower_y", dy, bed.MinY+5, bed.MaxY-45)
}

// keepSettings finishes the settings of a project printed on its own model
// with other filaments: the changed filaments are system presets now (no
// parent, no changes of the person); everything else stays.
func keepSettings(out, c map[string]any, s Switch) ([]byte, error) {
	clear := func(k string) {
		l, ok := c[k].([]any)
		if !ok {
			return
		}
		l = append([]any{}, l...)
		for i := range s.changed {
			if 1+i < len(l)-1 {
				l[1+i] = ""
			}
		}
		out[k] = l
	}
	clear("inherits_group")
	clear("different_settings_to_system")
	if _, ok := c["filament_self_index"]; ok {
		var idx []any
		for i, f := range s.filaments {
			n := len(f.List("filament_extruder_variant"))
			if !s.changed[i] {
				if own, ok := ownBlock(c, "filament_extruder_variant", i, len(s.filaments)); ok {
					n = len(own)
				}
			}
			if n == 0 {
				n = 1
			}
			for j := 0; j < n; j++ {
				idx = append(idx, strconv.Itoa(i+1))
			}
		}
		out["filament_self_index"] = idx
	}
	// The layout may have moved where the nozzles reach (Place): towers too.
	if m := bedOf(c); m != nil {
		dx, dy := s.layoutShift(*m)
		shiftTowers(out, dx, dy, s.bed)
	}
	return json.MarshalIndent(out, "", "    ")
}

// ownBlock is the project's own value of filament i (0-based) for a filament
// setting: one value per filament, or several (one per extruder variant) told
// apart by filament_self_index.
func ownBlock(c map[string]any, k string, i, nf int) ([]any, bool) {
	l, ok := c[k].([]any)
	if !ok {
		if v, ok := c[k]; ok && nf == 1 {
			return []any{v}, true
		}
		return nil, false
	}
	if len(l) == nf {
		return []any{l[i]}, true
	}
	idx, _ := c["filament_self_index"].([]any)
	if len(idx) != len(l) {
		return nil, false
	}
	var out []any
	want := strconv.Itoa(i + 1)
	for j, v := range idx {
		if fmt.Sprint(v) == want {
			out = append(out, l[j])
		}
	}
	return out, len(out) > 0
}

// bedOf is the printable area in project settings.
func bedOf(c map[string]any) *Box {
	l, _ := c["printable_area"].([]any)
	var area []string
	for _, v := range l {
		s, _ := v.(string)
		area = append(area, s)
	}
	if b, ok := bedBox(area); ok {
		return &b
	}
	return nil
}

func toAny(l []string) []any {
	out := make([]any, len(l))
	for i, v := range l {
		out[i] = v
	}
	return out
}

// resize makes a list n long: cut, or the last value repeated.
func resize(l []any, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = l[min(i, len(l)-1)]
	}
	return out
}

// fitLength is the project's value v shaped like the preset value it
// replaces (another printer may have another number of extruders).
func fitLength(v, preset any) any {
	lv, ok1 := v.([]any)
	lp, ok2 := preset.([]any)
	if !ok1 || !ok2 || len(lv) == len(lp) || len(lv) == 0 {
		return v
	}
	return resize(lv, len(lp))
}

// setFilamentValue puts the project's value of filament i for key k into the
// switched settings, in that filament's block.
func setFilamentValue(out, c map[string]any, k string, i, nf int, fils []presets.Preset) {
	src, ok := c[k].([]any)
	dst, ok2 := out[k].([]any)
	if !ok || !ok2 || len(src) == 0 || len(dst) == 0 {
		return
	}
	// The block of filament i in the new list.
	start, size := 0, 0
	for j, f := range fils {
		n := 1
		if raw, has := f.Config[k]; has {
			var l []any
			if json.Unmarshal(raw, &l) == nil {
				n = len(l)
			}
		}
		if j < i {
			start += n
		} else if j == i {
			size = n
		}
	}
	if start+size > len(dst) {
		return
	}
	// The project's block of filament i.
	var block []any
	switch {
	case len(src) == nf:
		block = []any{src[i]}
	case len(src)%nf == 0:
		per := len(src) / nf
		block = src[i*per : (i+1)*per]
	default:
		return
	}
	for j := 0; j < size; j++ {
		dst[start+j] = block[min(j, len(block)-1)]
	}
}
