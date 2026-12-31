package projects

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// On printers with two nozzles (H2D) the slicer decides which nozzle prints
// each filament. Left to itself ("Auto For Flush") it may spread the filaments
// over both nozzles, while the farm feeds them from the slots a person chose,
// which hang on one nozzle or the other. So before slicing for a print the farm
// writes the nozzle of every chosen slot into the project ("Manual" mode).

// DefaultPhysicalExtruders is the logical-to-printer extruder map of Bambu
// dual-nozzle printers: logical 1 (left) is printer extruder 1, logical 2
// (right) is printer extruder 0.
var DefaultPhysicalExtruders = []int{1, 0}

// LogicalExtruder is the slicer's 1-based extruder for a printer extruder id
// (0 when the map does not have it).
func LogicalExtruder(physical []int, printerExtruder int) int {
	if len(physical) == 0 {
		physical = DefaultPhysicalExtruders
	}
	for i, e := range physical {
		if e == printerExtruder {
			return i + 1
		}
	}
	return 0
}

// PrinterExtruder is the printer's extruder id of a 1-based logical one (-1 when unknown).
func PrinterExtruder(physical []int, logical int) int {
	if len(physical) == 0 {
		physical = DefaultPhysicalExtruders
	}
	if logical < 1 || logical > len(physical) {
		return -1
	}
	return physical[logical-1]
}

var (
	projMapRe     = regexp.MustCompile(`"filament_map"\s*:\s*\[[^\]]*\]`)
	projModeRe    = regexp.MustCompile(`"filament_map_mode"\s*:\s*"[^"]*"`)
	plateRe       = regexp.MustCompile(`(?s)<plate>.*?</plate>`)
	plateModeRe   = regexp.MustCompile(`<metadata key="filament_map_mode" value="[^"]*"\s*/>`)
	plateMapsRe   = regexp.MustCompile(`<metadata key="filament_maps" value="[^"]*"\s*/>`)
	plateIDLineRe = regexp.MustCompile(`([ \t]*)<metadata key="plater_id" value="[^"]*"\s*/>`)
)

// WithNozzles writes a copy of the slicer project in to out with the filaments
// fixed to nozzles: nozzles maps a filament number (1-based) to the printer's
// extruder id; filaments not in it keep the nozzle the project gives them.
func WithNozzles(in, out string, nozzles map[int]int) error {
	return Prepare(in, out, Changes{Nozzles: nozzles})
}

// Changes are what the farm changes in a slicer project before slicing it
// for a print.
type Changes struct {
	// Nozzles fixes filaments (1-based) to printer extruders (see WithNozzles).
	Nozzles map[int]int
	// BedType is the plate to slice for, as the slicer names it
	// ("Textured PEI Plate"); "" keeps the project's plate.
	BedType string
	// Switch switches the project to another printer model first (PlanSwitch); nil keeps its printer.
	Switch *Switch
	// Merge prints filaments (1-based) as another one: filament -> filament
	// it merges into (several filaments on one spool, see merge.go).
	Merge map[int]int
	// Place puts the plates of a project on its own model where the nozzles
	// reach them (H2D), when its layout stands outside: the nozzles of
	// Nozzles, else those of Prefer (printer extruders with an AMS) or any.
	Place  bool
	Prefer []int
	// Colours are the colours of the spools the filaments (1-based) print
	// from ("#RRGGBB" or "RRGGBB[AA]"): one that is not the project's colour is
	// written into it, with its flushing volumes worked out again from
	// Bambu Studio's flush data in FlushDir (see recolour). A project switched
	// to another printer model gets all its flushing volumes worked out again
	// for the new model's nozzle. Nothing changes without FlushDir.
	Colours  map[int]string
	FlushDir string
	// Copies puts the whole project this many times on its plate, laid out
	// anew by the slicer (see arrangeCopies); 0 and 1 keep its own layout.
	Copies int
	// Counts are the products of every kind for a project of several kinds
	// (Meta.Mix), instead of Copies; a kind may be left out (0).
	Counts []int
	// Parts prints only these things (PlatePart.Key) of the plate PartPlate,
	// where they stand; no other plate is sliced (see keepParts).
	Parts     []string
	PartPlate int
}

// Empty tells whether there is nothing to change.
func (c Changes) Empty() bool {
	return len(c.Nozzles) == 0 && c.BedType == "" && c.Switch == nil && len(c.Merge) == 0 && !c.Place &&
		(len(c.Colours) == 0 || c.FlushDir == "")
}

var (
	projBedRe  = regexp.MustCompile(`"curr_bed_type"\s*:\s*"[^"]*"`)
	plateBedRe = regexp.MustCompile(`<metadata key="curr_bed_type" value="[^"]*"\s*/>`)
)

// Prepare writes a copy of the slicer project in to out with the changes.
func Prepare(in, out string, ch Changes) error {
	zr, err := zip.OpenReader(in)
	if err != nil {
		return err
	}
	defer zr.Close()
	var settings, model, modelSettings []byte
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
		var dst *[]byte
		switch f.Name {
		case "Metadata/project_settings.config":
			dst = &settings
		case mainModel:
			dst = &model
		case "Metadata/model_settings.config":
			dst = &modelSettings
		default:
			continue
		}
		if *dst, err = readZipFile(f); err != nil {
			return err
		}
	}
	if settings == nil {
		return fmt.Errorf("the project has no settings to change")
	}
	var own *Switch // the placement of a project on its own model (ch.Place)
	if ch.Switch != nil {
		if !ch.Switch.OK() {
			return fmt.Errorf("%s", ch.Switch.Text)
		}
		if len(ch.Nozzles) > 0 && ch.Switch.areas != nil {
			// At a print the nozzles of the loaded slots decide where the plates go.
			sw := *ch.Switch
			if err := sw.Place(usedExtruders(ch.Nozzles), nil); err != nil {
				return err
			}
			ch.Switch = &sw
		}
		var c map[string]any
		if err := json.Unmarshal(settings, &c); err != nil {
			return fmt.Errorf("project settings: %w", err)
		}
		from := bedOf(c)
		if settings, err = switchSettings(settings, *ch.Switch); err != nil {
			return err
		}
		if from != nil && model != nil {
			dx, dy := ch.Switch.layoutShift(*from)
			model = shiftLayout(model, modelSettings, *from, ch.Switch.bed, dx, dy)
		} else {
			model = nil // nothing to move
		}
	} else {
		var moved bool
		if ch.Place {
			if own, err = ownPlace(files, settings, modelSettings, ch.Nozzles, ch.Prefer); err != nil {
				return err
			}
		}
		if own != nil && own.shifted && (own.dx != 0 || own.dy != 0) && model != nil {
			model = shiftLayout(model, modelSettings, own.bed, own.bed, own.dx, own.dy)
			if settings, err = shiftSettingsTowers(settings, own.dx, own.dy, own.bed); err != nil {
				return err
			}
			moved = true
		}
		if !moved {
			model = nil
		}
	}
	var maps []int
	if ch.Switch != nil && ch.Switch.Nozzle > 0 {
		if maps, err = oneNozzleMaps(settings, ch.Switch.Nozzle, ch.Nozzles); err != nil {
			return err
		}
	} else if own != nil && own.Nozzle > 0 {
		if maps, err = oneNozzleMaps(settings, own.Nozzle, ch.Nozzles); err != nil {
			return err
		}
	} else if len(ch.Nozzles) > 0 {
		if maps, err = nozzleMaps(settings, ch.Nozzles); err != nil {
			return err
		}
	}
	if ch.BedType != "" {
		bed := []byte(`"curr_bed_type": ` + strconv.Quote(ch.BedType))
		settings = addOrReplace(settings, projBedRe, bed)
	}
	if settings, _, err = recolour(settings, ch.Colours, ch.FlushDir, ch.Switch != nil); err != nil {
		return err
	}
	merge := len(ch.Merge) > 0
	noPaint := merge && mergesAll(ch.Merge, filamentCount(settings))
	if merge {
		settings = remapNumbers(settings, mergeJSONRe, ch.Merge)
	}

	w, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	err = func() error {
		for _, f := range zr.File {
			var body []byte
			switch f.Name {
			case "Metadata/project_settings.config":
				body = settings
				if maps != nil {
					body = setProjectMaps(body, maps)
				}
			case mainModel:
				if model == nil && !noPaint {
					if err := zw.Copy(f); err != nil {
						return err
					}
					continue
				}
				body = model
				if body == nil {
					if body, err = readZipFile(f); err != nil {
						return err
					}
				}
				if noPaint {
					body = stripPaint(body)
				}
			case "Metadata/model_settings.config":
				b, err := readZipFile(f)
				if err != nil {
					return err
				}
				if maps != nil {
					b = setPlateMaps(b, maps)
				}
				if merge {
					b = remapNumbers(b, mergeMetaRe, ch.Merge)
				}
				if ch.BedType != "" {
					// A plate of its own type follows the project too.
					b = plateBedRe.ReplaceAllLiteral(b, []byte(`<metadata key="curr_bed_type" value="`+ch.BedType+`"/>`))
				}
				body = b
			case layerRanges:
				if !merge {
					if err := zw.Copy(f); err != nil {
						return err
					}
					continue
				}
				b, err := readZipFile(f)
				if err != nil {
					return err
				}
				body = remapNumbers(b, mergeRangeRe, ch.Merge)
			default:
				if !noPaint || !isObjectModel(f.Name) {
					if err := zw.Copy(f); err != nil {
						return err
					}
					continue
				}
				b, err := readZipFile(f)
				if err != nil {
					return err
				}
				body = stripPaint(b)
			}
			h := f.FileHeader
			h.Method = zip.Deflate
			fw, err := zw.CreateHeader(&h)
			if err != nil {
				return err
			}
			if _, err := fw.Write(body); err != nil {
				return err
			}
		}
		return zw.Close()
	}()
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out)
	}
	return err
}

// nozzleMaps is the new filament_map list (logical extruders, 1-based) of a project.
func nozzleMaps(settings []byte, nozzles map[int]int) ([]int, error) {
	var c struct {
		Types    []string `json:"filament_type"`
		Map      []string `json:"filament_map"`
		Physical []string `json:"physical_extruder_map"`
	}
	if err := json.Unmarshal(settings, &c); err != nil {
		return nil, fmt.Errorf("project settings: %w", err)
	}
	var physical []int
	for _, v := range c.Physical {
		n, err := strconv.Atoi(v)
		if err != nil {
			physical = nil
			break
		}
		physical = append(physical, n)
	}
	n := len(c.Types)
	maps := make([]int, n)
	for i := range maps {
		maps[i] = 1
		if i < len(c.Map) {
			if v, err := strconv.Atoi(c.Map[i]); err == nil && v > 0 {
				maps[i] = v
			}
		}
	}
	for slot, e := range nozzles {
		if slot < 1 || slot > n {
			return nil, fmt.Errorf("filament %d is not in the project", slot)
		}
		l := LogicalExtruder(physical, e)
		if l == 0 {
			return nil, fmt.Errorf("the project has no nozzle for printer extruder %d", e)
		}
		maps[slot-1] = l
	}
	return maps, nil
}

// usedExtruders are the printer extruders of a filament -> extruder map, sorted.
func usedExtruders(nozzles map[int]int) []int {
	seen := map[int]bool{}
	var out []int
	for _, e := range nozzles {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	sort.Ints(out)
	return out
}

// oneNozzleMaps puts every filament on the logical extruder nozzle: the plates
// of a switched project fit only where that nozzle reaches. nozzles (filament
// -> printer extruder, from the slots loaded) must agree.
func oneNozzleMaps(settings []byte, nozzle int, nozzles map[int]int) ([]int, error) {
	var c struct {
		Types    []string `json:"filament_type"`
		Physical []string `json:"physical_extruder_map"`
	}
	if err := json.Unmarshal(settings, &c); err != nil {
		return nil, fmt.Errorf("project settings: %w", err)
	}
	var physical []int
	for _, v := range c.Physical {
		n, err := strconv.Atoi(v)
		if err != nil {
			physical = nil
			break
		}
		physical = append(physical, n)
	}
	maps := make([]int, len(c.Types))
	for i := range maps {
		maps[i] = nozzle
	}
	for slot, e := range nozzles {
		if slot < 1 || slot > len(maps) {
			return nil, fmt.Errorf("filament %d is not in the project", slot)
		}
		if LogicalExtruder(physical, e) != nozzle {
			return nil, fmt.Errorf("the plates fit only where printer extruder %d reaches, but filament %d is loaded for extruder %d: load it in a slot of extruder %d",
				PrinterExtruder(physical, nozzle), slot, e, PrinterExtruder(physical, nozzle))
		}
	}
	return maps, nil
}

func setProjectMaps(b []byte, maps []int) []byte {
	q := make([]string, len(maps))
	for i, v := range maps {
		q[i] = strconv.Quote(strconv.Itoa(v))
	}
	list := []byte(`"filament_map": [` + strings.Join(q, ", ") + `]`)
	mode := []byte(`"filament_map_mode": "Manual"`)
	b = addOrReplace(b, projMapRe, list)
	return addOrReplace(b, projModeRe, mode)
}

// addOrReplace puts the JSON member kv in place of re's match, or first in the object.
func addOrReplace(b []byte, re *regexp.Regexp, kv []byte) []byte {
	if re.Match(b) {
		return re.ReplaceAllLiteral(b, kv)
	}
	i := strings.IndexByte(string(b), '{')
	if i < 0 {
		return b
	}
	out := append([]byte{}, b[:i+1]...)
	out = append(out, "\n    "...)
	out = append(out, kv...)
	out = append(out, ',')
	return append(out, b[i+1:]...)
}

// setPlateMaps sets every plate of model_settings.config to the manual map.
func setPlateMaps(b []byte, maps []int) []byte {
	s := make([]string, len(maps))
	for i, v := range maps {
		s[i] = strconv.Itoa(v)
	}
	mode := `<metadata key="filament_map_mode" value="Manual"/>`
	list := `<metadata key="filament_maps" value="` + strings.Join(s, " ") + `"/>`
	return plateRe.ReplaceAllFunc(b, func(p []byte) []byte {
		for _, kv := range []struct {
			re   *regexp.Regexp
			line string
		}{{plateModeRe, mode}, {plateMapsRe, list}} {
			if kv.re.Match(p) {
				p = kv.re.ReplaceAllLiteral(p, []byte(kv.line))
				continue
			}
			if m := plateIDLineRe.FindSubmatchIndex(p); m != nil {
				indent := string(p[m[2]:m[3]])
				p = append(p[:m[1]:m[1]], append([]byte("\n"+indent+kv.line), p[m[1]:]...)...)
			}
		}
		return p
	})
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, 64<<20))
}

// ownPlace is where the plates of a project on its own printer model go on a
// printer whose nozzles do not reach the whole bed (H2D): its own layout when
// the nozzles reach it, else moved only as far as they need (Switch.Place).
// nil: the printer's nozzles reach the whole bed, or nothing is known.
func ownPlace(files map[string]*zip.File, settings, modelSettings []byte, nozzles map[int]int, prefer []int) (*Switch, error) {
	var c map[string]any
	if err := json.Unmarshal(settings, &c); err != nil {
		return nil, fmt.Errorf("project settings: %w", err)
	}
	bed := bedOf(c)
	if bed == nil {
		return nil, nil
	}
	var list []string
	l, _ := c["extruder_printable_area"].([]any)
	for _, v := range l {
		s, _ := v.(string)
		list = append(list, s)
	}
	areas := nozzleAreas(list)
	if areas == nil {
		return nil, nil
	}
	boxes, _, err := readLayout(files, *bed, modelSettings)
	if err != nil || len(boxes) == 0 {
		return nil, nil // the layout is unknown: the slicer decides
	}
	model, _ := c["printer_model"].(string)
	s := &Switch{Model: model, From: model, own: true, bed: *bed, from: *bed, areas: areas}
	s.height, _ = strconv.ParseFloat(fmt.Sprint(c["printable_height"]), 64)
	pl, _ := c["physical_extruder_map"].([]any)
	for _, v := range pl {
		if n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(v))); err == nil {
			s.physical = append(s.physical, n)
		}
	}
	idx := make([]int, 0, len(boxes))
	for i := range boxes {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		s.plates = append(s.plates, boxes[i])
	}
	if err := s.Place(usedExtruders(nozzles), prefer); err != nil {
		return nil, err
	}
	return s, nil
}

// shiftSettingsTowers moves the wipe towers in project settings by dx, dy.
func shiftSettingsTowers(settings []byte, dx, dy float64, bed Box) ([]byte, error) {
	var c map[string]any
	if err := json.Unmarshal(settings, &c); err != nil {
		return nil, fmt.Errorf("project settings: %w", err)
	}
	if _, ok := c["wipe_tower_x"]; !ok {
		return settings, nil
	}
	shiftTowers(c, dx, dy, bed)
	return json.MarshalIndent(c, "", "    ")
}
