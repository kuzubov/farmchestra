package projects

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// A series can print several kinds of a product (each a slicer project of its
// own, one product on one plate) together on one plate. The farm writes them
// into one slicer project: one product of every kind, the filaments they share
// joined. How many of each kind a print gets is decided at its start (see
// Changes.Counts); the project tells its kinds in mixFile (Meta.Mix).

// ErrCombine is returned when kinds cannot be printed on one plate.
var ErrCombine = errors.New("these products cannot share a plate")

// mixFile in a 3MF made by Combine describes its kinds.
const mixFile = "Metadata/farm_mix.json"

// maxCombine is the most mesh data (bytes) Combine takes: it is held in memory.
const maxCombine = 1 << 30

// Mix are the kinds of product a slicer project holds, one of each.
type Mix struct {
	Kinds []MixKind `json:"kinds"`
}

// MixKind is one kind: its objects are the ones whose name starts with
// kindMark of its place in the list (from 1).
type MixKind struct {
	Name  string `json:"name"`
	Items int    `json:"items"` // objects of one product
	// Each is how many products of the kind go into one set: the farm fills a
	// plate with whole sets, so all kinds are ready at about the same time.
	Each int `json:"each"`
	// Filaments are the filaments (1-based) the kind prints with, Grams what
	// one product takes of each.
	Filaments []int     `json:"filaments"`
	Grams     []float64 `json:"grams"`
}

// SetSize is the number of products in one set.
func (m *Mix) SetSize() int {
	n := 0
	for _, k := range m.Kinds {
		n += k.Each
	}
	return n
}

// Objects is how many objects the given products of every kind are.
func (m *Mix) Objects(counts []int) int {
	n := 0
	for i, k := range m.Kinds {
		if i < len(counts) {
			n += counts[i] * k.Items
		}
	}
	return n
}

// Uses is what the given products of every kind take of each filament (grams,
// without the wipe tower); a filament not in it is not printed with.
func (m *Mix) Uses(counts []int) map[int]float64 {
	out := map[int]float64{}
	for i, k := range m.Kinds {
		if i >= len(counts) || counts[i] < 1 {
			continue
		}
		for j, f := range k.Filaments {
			if j < len(k.Grams) {
				out[f] += k.Grams[j] * float64(counts[i])
			}
		}
	}
	return out
}

// PieceGrams is what one product of every kind weighs, all filaments.
func (m *Mix) PieceGrams() []float64 {
	out := make([]float64, len(m.Kinds))
	for i, k := range m.Kinds {
		for _, g := range k.Grams {
			out[i] += g
		}
	}
	return out
}

// Counts are the products of every kind in n sets.
func (m *Mix) Counts(n int) []int {
	out := make([]int, len(m.Kinds))
	for i, k := range m.Kinds {
		out[i] = n * k.Each
	}
	return out
}

// KindSource is one kind to combine: a slicer project with one product.
type KindSource struct {
	Name string
	File string
	// Used are the filaments (1-based) the sliced project prints with, Grams
	// what it takes of each.
	Used  []int
	Grams []float64
	Each  int // see MixKind.Each
}

func kindMark(kind int) string { return "K" + strconv.Itoa(kind) + " " }

// kindOfName is the kind an object of a combined project belongs to (0 = none).
func kindOfName(name string) int {
	if !strings.HasPrefix(name, "K") {
		return 0
	}
	num, _, ok := strings.Cut(name[1:], " ")
	n, err := strconv.Atoi(num)
	if !ok || err != nil || n < 1 {
		return 0
	}
	return n
}

// filamentKeys are the settings with a value per filament whose names do not
// start with "filament_".
var filamentKeys = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`activate_air_filtration additional_cooling_fan_speed additional_fan_full_speed_layer
		activate_chamber_temp_control chamber_temperature chamber_temperatures circle_compensation_speed
		close_additional_fan_first_x_layers close_fan_the_first_x_layers complete_print_exhaust_fan_speed
		cooling_perimeter_transition_distance cooling_slowdown_logic cool_plate_temp cool_plate_temp_initial_layer
		counter_coef_1 counter_coef_2 counter_coef_3 counter_limit_max counter_limit_min default_filament_colour
		diameter_limit dont_slow_down_outer_wall during_print_exhaust_fan_speed effect_plate_temp
		effect_plate_temp_initial_layer eng_plate_temp eng_plate_temp_initial_layer fan_cooling_layer_time fan_max_speed
		fan_min_speed fins_extrude_safe_temp first_x_layer_fan_speed full_fan_speed_layer hole_coef_1 hole_coef_2
		hole_coef_3 hole_limit_max hole_limit_min hot_plate_temp hot_plate_temp_initial_layer idle_temperature
		impact_strength_z internal_bridge_fan_speed ironing_fan_speed long_retractions_when_ec
		no_slow_down_for_cooling_on_outwalls nozzle_temperature nozzle_temperature_initial_layer
		nozzle_temperature_range_high nozzle_temperature_range_low optional_cooling_fan_speed overhang_fan_speed
		overhang_fan_threshold override_process_overhang_speed pre_start_fan_time pressure_advance
		adaptive_pressure_advance adaptive_pressure_advance_bridges adaptive_pressure_advance_model
		adaptive_pressure_advance_overhangs enable_pressure_advance enable_overhang_bridge_fan
		close_optional_fan_first_x_layers first_x_layer_optional_fan_speed first_x_layer_part_fan_speed
		optional_fan_full_speed_layer overhang_threshold_participating_cooling reduce_fan_stop_start_freq
		required_nozzle_HRC retraction_distances_when_ec slow_down_for_layer_cooling slow_down_layer_time
		slow_down_min_speed supertack_plate_temp supertack_plate_temp_initial_layer support_material_interface_fan_speed
		temperature_vitrification textured_cool_plate_temp textured_cool_plate_temp_initial_layer textured_plate_temp
		textured_plate_temp_initial_layer volumetric_speed_coefficients pellet_flow_coefficient`) {
		filamentKeys[k] = true
	}
}

func isFilamentKey(k string) bool {
	return filamentKeys[k] || strings.HasPrefix(k, "filament_")
}

// objectKeys are process settings a single object can have its own value of.
var objectKeys = map[string]bool{}

// looseKeys may differ between the kinds: they are made anew for the combined
// project, or the first kind's value does.
var looseKeys = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`wall_loops sparse_infill_density skeleton_infill_density skin_infill_density sparse_infill_pattern top_shell_layers
		bottom_shell_layers top_shell_thickness bottom_shell_thickness top_surface_pattern bottom_surface_pattern
		internal_solid_infill_pattern infill_direction enable_support support_type support_style support_threshold_angle
		support_on_build_plate_only support_filament support_interface_filament brim_type brim_width
		brim_object_gap seam_position ironing_type wall_generator only_one_wall_top
		xy_hole_compensation xy_contour_compensation elefant_foot_compensation fuzzy_skin detect_thin_wall
		infill_wall_overlap wall_sequence`) {
		objectKeys[k] = true
	}
	for _, k := range strings.Fields(`wipe_tower_x wipe_tower_y wipe_tower_filament flush_volumes_matrix
		flush_volumes_vector flush_multiplier flush_multiplier_fast different_settings_to_system inherits_group print_settings_id curr_bed_type
		enable_prime_tower prime_tower_width prime_volume prime_tower_brim_width name version from
		first_layer_print_sequence other_layers_print_sequence other_layers_print_sequence_nums
		default_print_profile default_filament_profile print_compatible_printers has_scarf_joint_seam ams_nozzle_idx
		extruder_ams_count extruder_nozzle_stats extruder_nozzle_count extruder_colour thumbnail_size
		printer_notes notes filename_format post_process`) {
		looseKeys[k] = true
	}
}

// kindSettings is a kind's project settings while they are combined.
type kindSettings struct {
	c   map[string]any
	nf  int
	to  map[int]int // filament of the kind -> filament of the combined project
	own map[string]string
}

// block is the kind's value of filament i (0-based) for a filament setting. A
// single value of a project with several filaments is the value of all.
func (k kindSettings) block(key string, i int) ([]any, bool) {
	if b, ok := ownBlock(k.c, key, i, k.nf); ok {
		return b, true
	}
	if l, _ := k.c[key].([]any); len(l) == 1 {
		return slices.Clone(l), true
	}
	return nil, false
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func textValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	if len(b) > 40 {
		b = append(b[:40], "..."...)
	}
	return string(b)
}

// combineSettings joins the project settings of the kinds: the first one's,
// with the filaments of all. Settings a single object can have become the
// objects' own (kindSettings.own) where a kind differs.
func combineSettings(names []string, raw [][]byte, used [][]int) (map[string]any, []kindSettings, error) {
	ks := make([]kindSettings, len(raw))
	keys := map[string]bool{}
	for i, b := range raw {
		k := kindSettings{to: map[int]int{}, own: map[string]string{}}
		if err := json.Unmarshal(b, &k.c); err != nil {
			return nil, nil, fmt.Errorf("%s: project settings: %w", names[i], err)
		}
		if k.nf = len(settingList(k.c, "filament_colour")); k.nf == 0 {
			return nil, nil, fmt.Errorf("%s: the project has no filaments", names[i])
		}
		if s, _ := k.c["print_sequence"].(string); strings.Contains(s, "object") {
			return nil, nil, fmt.Errorf("%w: %s prints object by object", ErrCombine, names[i])
		}
		for key := range k.c {
			if l, ok := k.c[key].([]any); ok && isFilamentKey(key) && len(l) > 0 {
				keys[key] = true
			}
		}
		ks[i] = k
	}
	out := map[string]any{}
	for k, v := range ks[0].c {
		out[k] = v
	}

	// The filaments: the same one in two kinds is one spool.
	type fil struct{ kind, i int }
	var fils []fil
	same := func(a, b fil) bool {
		for key := range keys {
			if key == "filament_self_index" || strings.HasPrefix(key, "filament_map") ||
				strings.HasPrefix(key, "filament_nozzle_map") || strings.HasPrefix(key, "filament_volume_map") {
				continue
			}
			x, ok1 := ks[a.kind].block(key, a.i)
			y, ok2 := ks[b.kind].block(key, b.i)
			if !ok1 || !ok2 {
				continue // not written by every version of the slicer
			}
			if key == "filament_colour" || key == "default_filament_colour" || key == "filament_multi_colour" {
				if key == "filament_colour" && !strings.EqualFold(fmt.Sprint(x...), fmt.Sprint(y...)) {
					return false
				}
				continue
			}
			if !sameJSON(x, y) {
				return false
			}
		}
		return true
	}
	for i := range ks {
		for f := 1; f <= ks[i].nf; f++ {
			if !slices.Contains(used[i], f) {
				continue
			}
			n := slices.IndexFunc(fils, func(o fil) bool { return same(o, fil{i, f - 1}) })
			if n < 0 {
				n = len(fils)
				fils = append(fils, fil{i, f - 1})
			}
			ks[i].to[f] = n + 1
		}
		if len(ks[i].to) == 0 {
			return nil, nil, fmt.Errorf("%s: no filament is used", names[i])
		}
		first := ks[i].to[slices.Min(used[i])]
		for f := 1; f <= ks[i].nf; f++ {
			if ks[i].to[f] == 0 {
				ks[i].to[f] = first // nothing prints with it
			}
		}
	}
	for key := range keys {
		var all, other []any
		for _, f := range fils {
			if b, ok := ks[f.kind].block(key, f.i); ok {
				other = b // for a project written without the setting
				break
			}
		}
		for n, f := range fils {
			b, ok := ks[f.kind].block(key, f.i)
			if !ok {
				b = other
			}
			if key == "filament_self_index" {
				b = slices.Clone(b)
				for j := range b {
					b[j] = strconv.Itoa(n + 1)
				}
			}
			all = append(all, b...)
		}
		if all != nil {
			out[key] = all
		}
	}
	// The lists with a value for the process, every filament and the printer.
	for _, key := range []string{"different_settings_to_system", "inherits_group"} {
		first, _ := ks[0].c[key].([]any)
		if len(first) != ks[0].nf+2 {
			continue
		}
		l := []any{first[0]}
		for _, f := range fils {
			v := any("")
			if own, _ := ks[f.kind].c[key].([]any); len(own) == ks[f.kind].nf+2 {
				v = own[1+f.i]
			}
			l = append(l, v)
		}
		out[key] = append(l, first[len(first)-1])
	}
	// Flushing: as in the project two filaments are from, else the most any
	// project has (Bambu Studio's own values are worked out after, see recolour).
	if m := settingList(ks[0].c, "flush_volumes_matrix"); len(m) > 0 && len(m)%(ks[0].nf*ks[0].nf) == 0 {
		nozzles, most := len(m)/(ks[0].nf*ks[0].nf), 280.0
		for _, k := range ks {
			for _, v := range settingList(k.c, "flush_volumes_matrix") {
				f, _ := strconv.ParseFloat(v, 64)
				most = max(most, f)
			}
		}
		l := []any{}
		for e := range nozzles {
			for a := range fils {
				for b := range fils {
					v := strconv.FormatFloat(most, 'f', -1, 64)
					if a == b {
						v = "0"
					} else if k := ks[fils[a].kind]; fils[a].kind == fils[b].kind {
						own := settingList(k.c, "flush_volumes_matrix")
						if len(own) == nozzles*k.nf*k.nf {
							v = own[e*k.nf*k.nf+fils[a].i*k.nf+fils[b].i]
						}
					}
					l = append(l, v)
				}
			}
		}
		out["flush_volumes_matrix"] = l
	}
	if v := settingList(ks[0].c, "flush_volumes_vector"); len(v) == 2*ks[0].nf {
		l := []any{}
		for range 2 * len(fils) {
			l = append(l, v[0])
		}
		out["flush_volumes_vector"] = l
	}

	// Everything else is of the whole plate: it must be the same.
	var diffs []string
	all := map[string]bool{}
	for _, k := range ks {
		for key := range k.c {
			all[key] = true
		}
	}
	filamentRef := func(k kindSettings, key string, v any) any {
		if key != "support_filament" && key != "support_interface_filament" {
			return v
		}
		if n, err := strconv.Atoi(textValue(v)); err == nil && k.to[n] > 0 {
			return strconv.Itoa(k.to[n])
		}
		return v
	}
	for key := range all {
		if keys[key] || isFilamentKey(key) || looseKeys[key] {
			continue
		}
		base, ok := ks[0].c[key]
		base = filamentRef(ks[0], key, base)
		if ok {
			out[key] = base
		}
		for i := 1; i < len(ks); i++ {
			v, has := ks[i].c[key]
			v = filamentRef(ks[i], key, v)
			if has && ok && sameJSON(v, base) {
				continue
			}
			if text, plain := v.(string); objectKeys[key] && plain {
				ks[i].own[key] = text
				continue
			}
			if !has || !ok {
				continue // written by another version of the slicer: its default does
			}
			diffs = append(diffs, fmt.Sprintf("%s (%s: %s, %s: %s)", key, names[0], textValue(base), names[i], textValue(v)))
		}
	}
	if len(diffs) > 0 {
		sort.Strings(diffs)
		more := ""
		if len(diffs) > 5 {
			more = fmt.Sprintf(" and %d more", len(diffs)-5)
			diffs = diffs[:5]
		}
		return nil, nil, fmt.Errorf("%w: they are set up differently: %s%s", ErrCombine, strings.Join(diffs, "; "), more)
	}
	if len(fils) > 1 { // kinds in their own colours change filament on every layer
		out["enable_prime_tower"] = "1"
	}
	if _, ok := out["wipe_tower_filament"]; ok {
		out["wipe_tower_filament"] = "0"
	}
	return out, ks, nil
}

var (
	resourcesRe    = regexp.MustCompile(`(?s)<resources>(.*?)</resources>`)
	otherResRe     = regexp.MustCompile(`<(?:basematerials|m:colorgroup|m:texture2d|m:compositematerials|m:multiproperties)\b`)
	objectTagRe    = regexp.MustCompile(`(<object\b[^>]*?\bid=")(\d+)(")`)
	componentTagRe = regexp.MustCompile(`<component\b[^>]*>`)
	componentIDRe  = regexp.MustCompile(`(\bobjectid=")(\d+)(")`)
	componentPath  = regexp.MustCompile(`(\bp:path=")([^"]*)(")`)
	configObjectRe = regexp.MustCompile(`(?s)[ \t]*<object id="(\d+)"[^>]*>.*?</object>[ \t]*\r?\n?`)
	objectNameRe   = regexp.MustCompile(`(<metadata key="name" value=")([^"]*)(")`)
	partIDRe       = regexp.MustCompile(`(<part\b[^>]*?\bid=")(\d+)(")`)
	partStartRe    = regexp.MustCompile(`<part\b`)
	paintValueRe   = regexp.MustCompile(`( paint_color=")([^"]*)(")`)
)

func shiftID(b []byte, re *regexp.Regexp, by int) []byte {
	return re.ReplaceAllFunc(b, func(m []byte) []byte {
		g := re.FindSubmatch(m)
		n, _ := strconv.Atoi(string(g[2]))
		return []byte(string(g[1]) + strconv.Itoa(n+by) + string(g[3]))
	})
}

var uuidTagRe = regexp.MustCompile(`(<(object|component)\b[^>]*?p:UUID=")([0-9a-fA-F]{8})(-)`)

// shiftUUIDs moves the UUIDs of objects and their components on by a number of
// objects. The slicers number them ("0000000N-..." for object N, "000N000M-..."
// for its part M and for the mesh of that part in a mesh file) and take meshes
// with the same UUID or the same id for one mesh, whatever file they are in.
func shiftUUIDs(b []byte, by int, meshFile bool) []byte {
	return uuidTagRe.ReplaceAllFunc(b, func(m []byte) []byte {
		g := uuidTagRe.FindSubmatch(m)
		n, _ := strconv.ParseUint(string(g[3]), 16, 32)
		step := uint64(by)
		if meshFile || string(g[2]) == "component" {
			step <<= 16
		}
		return []byte(fmt.Sprintf("%s%08x%s", g[1], uint32(n+step), g[4]))
	})
}

// Combine writes one slicer project with one product of every kind to out.
// The objects stand on top of each other: the slicer lays them out when a
// print is made (Changes.Counts). flushDir is Bambu Studio's flush data, to
// work out the flushing between the filaments of different kinds ("" = none).
func Combine(kinds []KindSource, flushDir, out string) (*Mix, error) {
	if len(kinds) < 2 {
		return nil, fmt.Errorf("%w: it takes at least two", ErrCombine)
	}
	names := make([]string, len(kinds))
	parts := make([]projectParts, len(kinds))
	raw, used := make([][]byte, len(kinds)), make([][]int, len(kinds))
	for i, k := range kinds {
		p, err := readParts(k.File)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k.Name, err)
		}
		if p.layerGcode {
			return nil, fmt.Errorf("%w: %s has colour changes or pauses at layers", ErrCombine, k.Name)
		}
		names[i], parts[i], raw[i], used[i] = k.Name, p, p.settings, k.Used
	}
	settings, ks, err := combineSettings(names, raw, used)
	if err != nil {
		return nil, err
	}

	mix := &Mix{}
	var resources, build, objects, instances, rels bytes.Buffer
	type meshFile struct {
		name string
		data []byte
	}
	var meshes []meshFile
	off, ident, objectsBefore, size := 0, 0, 0, int64(0)
	for i, k := range kinds {
		p, mark := parts[i], kindMark(i+1)
		res := resourcesRe.FindSubmatch(p.model)
		if res == nil || otherResRe.Match(res[1]) {
			return nil, fmt.Errorf("%s: the project is written in a way the farm does not know", k.Name)
		}
		folder := "3D/Objects/k" + strconv.Itoa(i+1) + "_"
		moved := map[string]string{} // mesh file of the kind -> its new name
		body := componentTagRe.ReplaceAllFunc(res[1], func(c []byte) []byte {
			g := componentPath.FindSubmatch(c)
			if g == nil {
				return shiftID(c, componentIDRe, off) // a mesh of the main file
			}
			c = shiftID(c, componentIDRe, off)
			from := strings.TrimPrefix(string(g[2]), "/")
			if moved[from] == "" {
				moved[from] = folder + path.Base(from)
			}
			return componentPath.ReplaceAll(c, []byte("${1}/"+moved[from]+"${3}"))
		})
		body = shiftID(body, objectTagRe, off)
		body = shiftUUIDs(body, objectsBefore, false)
		if body, err = remapPaint(body, ks[i].to); err != nil {
			return nil, fmt.Errorf("%s: %w", k.Name, err)
		}
		resources.Write(body)

		items := buildItemRe.FindAll(p.model, -1)
		placed := instanceRe.FindAll(p.plates, -1)
		if len(items) == 0 || len(items) != len(placed) {
			return nil, fmt.Errorf("%w: %s has %d objects, %d of them on the plate", ErrCombine, k.Name, len(items), len(placed))
		}
		for _, it := range items {
			it = shiftID(it, componentIDRe, off)
			build.WriteString("  ")
			build.Write(itemUUIDRe.ReplaceAll(it, []byte("${1}"+newUUID()+"${2}")))
			build.WriteString("\n")
		}
		for _, in := range placed {
			obj := instObjectRe.FindSubmatch(in)
			if obj == nil {
				return nil, fmt.Errorf("%s: the project is written in a way the farm does not know", k.Name)
			}
			id, _ := strconv.Atoi(string(obj[1]))
			ident++
			in = instObjectRe.ReplaceAll(in, []byte(`key="object_id" value="`+strconv.Itoa(id+off)+`"`))
			instances.Write(identifyRe.ReplaceAll(in, []byte("${1}"+strconv.Itoa(ident)+"${3}")))
		}
		for _, m := range configObjectRe.FindAllSubmatch(p.plates, -1) {
			id, _ := strconv.Atoi(string(m[1]))
			objects.Write(kindObject(shiftID(m[0], partIDRe, off), id+off, mark, ks[i]))
		}

		most := off
		for _, g := range objectTagRe.FindAllSubmatch(res[1], -1) {
			id, _ := strconv.Atoi(string(g[2]))
			most = max(most, id+off)
		}

		zr, err := zip.OpenReader(k.File)
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			switch f.Name {
			case "Metadata/layer_heights_profile.txt", "Metadata/brim_ear_points.txt", layerRanges:
				if f.UncompressedSize64 > 0 && (f.Name != layerRanges || hasRanges(f)) {
					zr.Close()
					return nil, fmt.Errorf("%w: %s has layer heights or brim ears drawn by hand", ErrCombine, k.Name)
				}
			}
			to := moved[f.Name]
			if to == "" {
				continue
			}
			if size += int64(f.UncompressedSize64); size > maxCombine {
				zr.Close()
				return nil, fmt.Errorf("%w: their models are too detailed (over %d MB together)", ErrCombine, maxCombine>>20)
			}
			b, err := readZipFile(f)
			if err == nil {
				for _, g := range objectTagRe.FindAllSubmatch(b, -1) {
					id, _ := strconv.Atoi(string(g[2]))
					most = max(most, id+off)
				}
				b, err = remapPaint(shiftID(shiftUUIDs(b, objectsBefore, true), objectTagRe, off), ks[i].to)
			}
			if err != nil {
				zr.Close()
				return nil, fmt.Errorf("%s: %w", k.Name, err)
			}
			meshes = append(meshes, meshFile{to, b})
			delete(moved, f.Name)
		}
		zr.Close()
		if len(moved) > 0 {
			return nil, fmt.Errorf("%s: a mesh of the project is missing", k.Name)
		}

		off = most
		objectsBefore += bytes.Count(res[1], []byte("<object "))

		mk := MixKind{Name: k.Name, Items: len(items), Each: max(1, k.Each)}
		for j, f := range k.Used {
			at := slices.Index(mk.Filaments, ks[i].to[f])
			if at < 0 {
				at = len(mk.Filaments)
				mk.Filaments, mk.Grams = append(mk.Filaments, ks[i].to[f]), append(mk.Grams, 0)
			}
			if j < len(k.Grams) {
				mk.Grams[at] += k.Grams[j]
			}
		}
		mix.Kinds = append(mix.Kinds, mk)
	}

	model := string(parts[0].model)
	head := model[:strings.Index(model, "<resources>")]
	doc := head + "<resources>" + resources.String() + "</resources>\n <build>\n" + build.String() + " </build>\n</model>\n"
	var maps []string
	for _, v := range settingList(settings, "filament_map") {
		maps = append(maps, v)
	}
	plate := "  <plate>\n    <metadata key=\"plater_id\" value=\"1\"/>\n    <metadata key=\"plater_name\" value=\"\"/>\n" +
		"    <metadata key=\"locked\" value=\"false\"/>\n"
	if mode, _ := settings["filament_map_mode"].(string); mode != "" && len(maps) > 0 {
		plate += "    <metadata key=\"filament_map_mode\" value=\"" + mode + "\"/>\n    <metadata key=\"filament_maps\" value=\"" +
			strings.Join(maps, " ") + "\"/>\n"
	}
	config := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<config>\n" + objects.String() + plate + instances.String() + "  </plate>\n</config>\n"
	set, err := json.MarshalIndent(settings, "", "    ")
	if err != nil {
		return nil, err
	}
	if flushDir != "" {
		if set, _, err = recolour(set, nil, flushDir, true); err != nil {
			return nil, err
		}
	}
	pack, err := packageFiles(kinds[0].File)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", kinds[0].Name, err)
	}
	for i, m := range meshes {
		rel := relTargetRe.ReplaceAll(pack.meshRel, []byte("${1}/"+m.name+"${2}"))
		rels.WriteString(" ")
		rels.Write(relIDRe.ReplaceAll(rel, []byte("${1}rel-"+strconv.Itoa(i+1)+"${2}")))
		rels.WriteString("\n")
	}
	about, _ := json.Marshal(mix)

	w, err := os.Create(out)
	if err != nil {
		return nil, err
	}
	zw := zip.NewWriter(w)
	put := func(name string, b []byte) {
		if err != nil {
			return
		}
		fw, cerr := zw.Create(name)
		if err = cerr; err == nil {
			_, err = fw.Write(b)
		}
	}
	put(typesFile, pack.types)
	put(rootRels, pack.root)
	put(mainModel, []byte(doc))
	put(modelRels, slices.Concat(pack.head, []byte("\n"), rels.Bytes(), []byte("</Relationships>\n")))
	for _, m := range meshes {
		put(m.name, m.data)
	}
	put(settingsFile, set)
	put(platesFile, []byte(config))
	put(mixFile, about)
	if err == nil {
		err = zw.Close()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	return mix, err
}

const (
	typesFile = "[Content_Types].xml"
	rootRels  = "_rels/.rels"
	modelRels = "3D/_rels/3dmodel.model.rels"
)

var (
	relTagRe    = regexp.MustCompile(`<Relationship\b[^>]*/>`)
	relTargetRe = regexp.MustCompile(`(\bTarget=")[^"]*(")`)
	relIDRe     = regexp.MustCompile(`(\bId=")[^"]*(")`)
)

// packageParts are the parts of a 3MF that say what its files are, taken from
// a project the slicer wrote.
type packageParts struct {
	types, root []byte
	head        []byte // of the list of mesh files, up to its first entry
	meshRel     []byte // an entry of it
}

func packageFiles(file string) (packageParts, error) {
	var p packageParts
	zr, err := zip.OpenReader(file)
	if err != nil {
		return p, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != typesFile && f.Name != rootRels && f.Name != modelRels {
			continue
		}
		b, err := readZipFile(f)
		if err != nil {
			return p, err
		}
		switch f.Name {
		case typesFile:
			p.types = b
		case rootRels: // without the pictures, which stay behind
			p.root = relTagRe.ReplaceAllFunc(b, func(r []byte) []byte {
				if bytes.Contains(r, []byte(mainModel)) {
					return r
				}
				return nil
			})
		case modelRels:
			if at := relTagRe.FindIndex(b); at != nil {
				p.head, p.meshRel = bytes.TrimRight(b[:at[0]], " \t\r\n"), b[at[0]:at[1]]
			}
		}
	}
	if p.types == nil || p.root == nil || p.meshRel == nil {
		return p, errors.New("the project is written in a way the farm does not know")
	}
	return p, nil
}

func hasRanges(f *zip.File) bool {
	b, err := readZipFile(f)
	return err != nil || bytes.Contains(b, []byte("<range"))
}

// kindObject is an object of model_settings with its new id, the mark of its
// kind in the name, the filaments of the combined project and the settings
// only this kind has.
func kindObject(b []byte, id int, mark string, k kindSettings) []byte {
	b = remapNumbers(b, mergeMetaRe, k.to)
	head, rest := b, []byte(nil)
	if at := partStartRe.FindIndex(b); at != nil {
		head, rest = b[:at[0]], b[at[0]:]
	}
	open := bytes.IndexByte(head, '>') + 1
	tag := configObjectIDRe.ReplaceAll(head[:open], []byte(`<object id="`+strconv.Itoa(id)+`"`))
	meta := head[open:]
	var add strings.Builder
	if objectNameRe.Match(meta) {
		meta = objectNameRe.ReplaceAll(meta, []byte("${1}"+mark+"${2}${3}"))
	} else {
		add.WriteString("\n    <metadata key=\"name\" value=\"" + mark + "\"/>")
	}
	own := map[string]string{"extruder": strconv.Itoa(k.to[1])}
	for key, v := range k.own {
		own[key] = v
	}
	keys := make([]string, 0, len(own))
	for key := range own {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !bytes.Contains(meta, []byte(`key="`+key+`"`)) {
			add.WriteString("\n    <metadata key=\"" + key + "\" value=\"" + own[key] + "\"/>")
		}
	}
	return slices.Concat(tag, []byte(add.String()), meta, rest)
}

var configObjectIDRe = regexp.MustCompile(`<object id="\d+"`)

// remapPaint rewrites the filaments painted on the triangles of a mesh file.
func remapPaint(b []byte, to map[int]int) ([]byte, error) {
	if !bytes.Contains(b, []byte(" paint_color=")) {
		return b, nil
	}
	same := true
	for from, n := range to {
		same = same && from == n
	}
	if same {
		return b, nil
	}
	var bad error
	seen := map[string]string{}
	b = paintValueRe.ReplaceAllFunc(b, func(m []byte) []byte {
		g := paintValueRe.FindSubmatch(m)
		v, ok := seen[string(g[2])]
		if !ok {
			var err error
			if v, err = remapTriangle(string(g[2]), to); err != nil {
				bad = err
				return m
			}
			seen[string(g[2])] = v
		}
		return []byte(string(g[1]) + v + string(g[3]))
	})
	return b, bad
}

var errPaint = errors.New("the painted colours are written in a way the farm does not know")

// remapTriangle rewrites the paint of one triangle: a tree of hex digits, read
// from the end. The low two bits of a digit are the number of split sides (then
// its children follow), 0 marks a leaf with the filament in the high two bits;
// 3 there means the filament is 3 or more: 3 + the next digits (15 goes on).
func remapTriangle(s string, to map[int]int) (string, error) {
	pos := len(s)
	next := func() (int, error) {
		if pos == 0 {
			return 0, errPaint
		}
		pos--
		n, err := strconv.ParseUint(s[pos:pos+1], 16, 8)
		if err != nil {
			return 0, errPaint
		}
		return int(n), nil
	}
	var out []int
	var node func(depth int) error
	node = func(depth int) error {
		d, err := next()
		if err != nil || depth > 64 {
			return errPaint
		}
		if sides := d & 3; sides != 0 {
			out = append(out, d)
			for range sides + 1 {
				if err := node(depth + 1); err != nil {
					return err
				}
			}
			return nil
		}
		state := d >> 2
		if state == 3 {
			for {
				n, err := next()
				if err != nil {
					return err
				}
				state += n
				if n < 15 {
					break
				}
			}
		}
		if n, ok := to[state]; ok && state > 0 {
			state = n
		}
		if state < 3 {
			out = append(out, state<<2)
			return nil
		}
		out = append(out, 12)
		for state -= 3; state >= 15; state -= 15 {
			out = append(out, 15)
		}
		out = append(out, state)
		return nil
	}
	if err := node(0); err != nil {
		return "", err
	}
	if pos != 0 {
		return "", errPaint
	}
	var b strings.Builder
	for i := len(out) - 1; i >= 0; i-- {
		b.WriteString(strings.ToUpper(strconv.FormatInt(int64(out[i]), 16)))
	}
	return b.String(), nil
}
