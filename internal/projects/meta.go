package projects

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Filament is one filament a file uses.
type Filament struct {
	Slot    int     `json:"slot,omitempty"` // 1-based filament number in the slicer
	Type    string  `json:"type,omitempty"`
	Color   string  `json:"color,omitempty"` // #RRGGBB
	Profile string  `json:"profile,omitempty"`
	UsedG   float64 `json:"used_g,omitempty"`
	UsedM   float64 `json:"used_m,omitempty"`
}

// Plate is one build plate of a slicer project or a sliced file.
type Plate struct {
	Index     int        `json:"index"`
	Name      string     `json:"name,omitempty"`
	Objects   []string   `json:"objects,omitempty"`
	TimeS     int        `json:"time_s,omitempty"`   // print time estimate (sliced files)
	WeightG   float64    `json:"weight_g,omitempty"` // filament weight (sliced files)
	Filaments []Filament `json:"filaments,omitempty"`
	// FilamentMaps is the slicer's nozzle (logical extruder, 1-based) of every
	// filament of the file on this plate; sliced files of multi-nozzle printers only.
	FilamentMaps []int `json:"filament_maps,omitempty"`
	// FilamentChanges is how often the print switches filament (sliced files).
	FilamentChanges int `json:"filament_changes,omitempty"`
	// Box is where the printed parts of the plate stand, relative to the
	// plate (slicer projects; nil when unknown).
	Box *Box `json:"box,omitempty"`
	// Footprint is all the plate takes on the bed once sliced: the parts with
	// the wipe tower, brim and skirt (sliced Bambu/Orca 3MF; nil when unknown).
	Footprint *Box `json:"footprint,omitempty"`
	// Outlines are the ground outlines of the placed parts, relative to the
	// plate, for the wipe tower check; read fresh only.
	Outlines []Outline `json:"-"`
}

// Area is what the plate takes on the bed: the footprint once sliced (wipe
// tower included) joined with the parts, nil when unknown.
func (p Plate) Area() *Box {
	if p.Box == nil {
		return p.Footprint
	}
	b := *p.Box
	if f := p.Footprint; f != nil {
		b.MinX, b.MinY = math.Min(b.MinX, f.MinX), math.Min(b.MinY, f.MinY)
		b.MaxX, b.MaxY = math.Max(b.MaxX, f.MaxX), math.Max(b.MaxY, f.MaxY)
	}
	return &b
}

// Meta is what the server reads from a slicer project or a print file.
type Meta struct {
	// Sliced is true for files a printer can print (G-code, .gcode.3mf).
	Sliced       bool    `json:"sliced"`
	App          string  `json:"app,omitempty"`           // slicer that wrote the file
	PrinterModel string  `json:"printer_model,omitempty"` // e.g. "Bambu Lab H2S"
	PrinterID    string  `json:"printer_profile,omitempty"`
	Nozzle       float64 `json:"nozzle,omitempty"`
	LayerHeight  float64 `json:"layer_height,omitempty"`
	PrintProfile string  `json:"print_profile,omitempty"`
	// ProfileParents are the system presets the project's own presets come
	// from (inherits_group: process, each filament, printer; "" = a system preset).
	ProfileParents []string `json:"profile_parents,omitempty"`
	BedType        string   `json:"bed_type,omitempty"` // slicer's plate name (curr_bed_type)
	// Nozzles is the nozzle diameter of every extruder of the slicer printer.
	Nozzles []float64 `json:"nozzles,omitempty"`
	// Bed is the printable area and BuildHeight the build height of the
	// slicer printer (slicer projects).
	Bed         *Box    `json:"bed,omitempty"`
	BuildHeight float64 `json:"build_height,omitempty"`
	// PlateTemps is the bed temperature of every filament (index = number - 1)
	// on each plate type, by the slicer's key ("textured_plate",
	// "supertack_plate"); 0 = the filament cannot be printed on that plate.
	PlateTemps map[string][]int `json:"plate_temps,omitempty"`
	TimeS      int              `json:"time_s,omitempty"`
	WeightG    float64          `json:"weight_g,omitempty"`
	Filaments  []Filament       `json:"filaments,omitempty"`
	Plates     []Plate          `json:"plates,omitempty"`
	// GcodePlates are the plates sliced into a .gcode.3mf (each can be printed).
	GcodePlates []int `json:"gcode_plates,omitempty"`
	// PhysicalExtruders maps the slicer's logical extruders (index) to the
	// printer's own extruder ids; multi-nozzle printers only.
	PhysicalExtruders []int `json:"physical_extruders,omitempty"`
	// FilamentChanges is how often the print switches filament, all plates
	// together (sliced files).
	FilamentChanges int `json:"filament_changes,omitempty"`
	// Tower is the wipe (prime) tower of a slicer project; nil when the file
	// has none or one filament only.
	Tower *Tower `json:"tower,omitempty"`
	// Mix are the kinds of product of a project the farm combined (see
	// Combine); nil for every other file.
	Mix   *Mix   `json:"mix,omitempty"`
	Error string `json:"error,omitempty"` // the file could not be read
	// V is the MetaVersion the record was read with; older records are read again.
	V int `json:"v,omitempty"`
}

// MetaVersion grows when Read learns more, so stored records are read again.
// 2: nozzles, plate temperatures, plate of G-code files.
// 3: bed, build height and where the objects stand on every plate.
// 4: wipe tower.
// 5: rib tower from the Bambu Studio 2.09 key prime_tower_rib_wall.
// 6: filament changes of the A2L (first load in an indented line).
const MetaVersion = 6

// plateTemps collects "<plate>_plate_temp" settings (not the first layer ones).
func plateTemps(keys map[string][]string) map[string][]int {
	out := map[string][]int{}
	for k, vals := range keys {
		if !strings.HasSuffix(k, "_plate_temp") || len(vals) == 0 {
			continue
		}
		temps := make([]int, len(vals))
		for i, v := range vals {
			f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
			temps[i] = int(f)
		}
		out[strings.TrimSuffix(k, "_temp")] = temps
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func floats(vals []string) []float64 {
	var out []float64
	for _, v := range vals {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return nil
		}
		out = append(out, f)
	}
	return out
}

// Kind of file by its name.
const (
	FileModel  = "model"  // geometry: STL, STEP, OBJ, ...
	FileSlicer = "slicer" // slicer project (3MF with settings)
	FilePrint  = "print"  // sliced, ready for a printer
	FileImage  = "image"
	FileOther  = "other"
)

var modelExt = map[string]bool{".stl": true, ".step": true, ".stp": true, ".obj": true, ".amf": true,
	".ply": true, ".f3d": true, ".f3z": true, ".scad": true, ".blend": true, ".iges": true, ".igs": true,
	".fbx": true, ".skp": true, ".dxf": true, ".svg": true, ".sldprt": true, ".x_t": true,
	// vector drawings (laser, cutting, embossing)
	".ai": true, ".eps": true, ".cdr": true, ".lbrn": true, ".lbrn2": true}

var imageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".heic": true}

// KindOf classifies a file by its name only. A plain .3mf is a slicer project
// until its content says otherwise (see Read).
func KindOf(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".gcode.3mf"), strings.HasSuffix(n, ".gcode"), strings.HasSuffix(n, ".bgcode"),
		strings.HasSuffix(n, ".gco"):
		return FilePrint
	case strings.HasSuffix(n, ".3mf"):
		return FileSlicer
	}
	ext := path.Ext(n)
	switch {
	case modelExt[ext]:
		return FileModel
	case imageExt[ext]:
		return FileImage
	}
	return FileOther
}

// Read extracts the metadata and the preview image (PNG, may be nil) of a
// 3MF or G-code file. Other files give an empty Meta.
func Read(file string) (Meta, []byte) { return ReadAs(file, file) }

// ReadAs is Read for a file whose type is given by another name (an upload
// stored under a temporary name).
func ReadAs(file, name string) (Meta, []byte) {
	m, thumb := readAs(file, name)
	m.V = MetaVersion
	return m, thumb
}

func readAs(file, name string) (Meta, []byte) {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".3mf"):
		return read3MF(file)
	case strings.HasSuffix(n, ".gcode"), strings.HasSuffix(n, ".gco"):
		f, err := os.Open(file)
		if err != nil {
			return Meta{Error: err.Error()}, nil
		}
		defer f.Close()
		m, thumb := readGcode(f, gcodeHead)
		m.Sliced = true
		return m, thumb
	}
	return Meta{}, nil
}

// errBefore: the part of the file asked for is before the tail at hand.
var errBefore = errors.New("not in the tail of the file")

// tailAt is the end of a file, read by the offsets of the whole file.
type tailAt struct {
	b    []byte
	base int64
}

func (t tailAt) ReadAt(p []byte, off int64) (int, error) {
	if off < t.base {
		return 0, errBefore
	}
	if off -= t.base; off >= int64(len(t.b)) {
		return 0, io.EOF
	}
	n := copy(p, t.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// ReadTail reads what each plate of a print file uses from the last bytes of
// the file; size is the size of the whole file. Slicers write it at the end: a
// 3MF is a ZIP with its list of contents last and the short slice_info.config
// after the G-code; G-code of Orca and Creality Print ends with the estimates.
// ok is false when the tail does not say how much filament is used.
func ReadTail(tail []byte, size int64, name string) (m Meta, ok bool) {
	at := tailAt{b: tail, base: size - int64(len(tail))}
	if !strings.HasSuffix(strings.ToLower(name), ".3mf") {
		m, _ = readGcode(bytes.NewReader(tail), gcodeHead)
		m.Sliced = true
		if at.base > 0 { // the slicer's name is at the top, changes are all over the file
			m.App, m.FilamentChanges = "", 0
		}
		return m, usesFilament(m.Filaments)
	}
	z, err := zip.NewReader(at, size)
	if err != nil {
		return Meta{}, false
	}
	for _, f := range z.File {
		if mm := plateGcodeRe.FindStringSubmatch(f.Name); mm != nil {
			i, _ := strconv.Atoi(mm[1])
			m.GcodePlates = append(m.GcodePlates, i)
			m.Sliced = true
		}
		if f.Name != "Metadata/slice_info.config" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return Meta{}, false
		}
		b, err := io.ReadAll(io.LimitReader(rc, 1<<20))
		rc.Close()
		if err != nil {
			return Meta{}, false
		}
		m.Plates = readSliceInfo(b)
	}
	sort.Ints(m.GcodePlates)
	for _, p := range m.Plates {
		ok = ok || usesFilament(p.Filaments)
	}
	return m, ok
}

func usesFilament(fs []Filament) bool {
	for _, f := range fs {
		if f.UsedG > 0 {
			return true
		}
	}
	return false
}

func read3MF(file string) (Meta, []byte) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return Meta{Error: "not a valid 3MF: " + err.Error()}, nil
	}
	defer z.Close()
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	read := func(name string, max int64) []byte {
		f := files[name]
		if f == nil {
			return nil
		}
		rc, err := f.Open()
		if err != nil {
			return nil
		}
		defer rc.Close()
		b, _ := io.ReadAll(io.LimitReader(rc, max))
		return b
	}

	var m Meta
	if b := read("3D/3dmodel.model", 64<<10); b != nil {
		if mm := appRe.FindSubmatch(b); mm != nil {
			m.App = string(mm[1])
		}
		// OrcaSlicer writes "Application: BambuStudio-..." for compatibility and
		// names itself in its own entry.
		if mm := orcaRe.FindSubmatch(b); mm != nil {
			m.App = "OrcaSlicer-" + strings.TrimSpace(string(mm[1]))
		}
	}
	if b := read("Metadata/project_settings.config", 4<<20); b != nil {
		readProjectSettings(&m, b)
	}
	if b := read(mixFile, 1<<20); b != nil {
		var mix Mix
		if json.Unmarshal(b, &mix) == nil && len(mix.Kinds) > 1 {
			m.Mix = &mix
		}
	}
	plates := readSliceInfo(read("Metadata/slice_info.config", 1<<20))
	settings := read("Metadata/model_settings.config", 4<<20)
	names := readModelSettings(settings)

	// Sliced plates carry their G-code inside.
	var gcodes []int
	for name := range files {
		if mm := plateGcodeRe.FindStringSubmatch(name); mm != nil {
			i, _ := strconv.Atoi(mm[1])
			gcodes = append(gcodes, i)
		}
	}
	sort.Ints(gcodes)
	m.Sliced = len(gcodes) > 0
	changes := map[int]int{}
	m.GcodePlates = gcodes
	if m.Sliced {
		// The G-code header has the printer and the estimates even when slice_info is thin.
		if f := files["Metadata/plate_"+strconv.Itoa(gcodes[0])+".gcode"]; f != nil {
			if rc, err := f.Open(); err == nil {
				gm, _ := readGcode(rc, gcodeHead)
				rc.Close()
				mergeGcode(&m, gm)
				changes[gcodes[0]] = gm.FilamentChanges
			}
		}
		for _, i := range gcodes[1:] {
			if f := files["Metadata/plate_"+strconv.Itoa(i)+".gcode"]; f != nil {
				if rc, err := f.Open(); err == nil {
					changes[i] = countChanges(rc)
					rc.Close()
				}
			}
		}
	}

	// Plates: from slice_info (sliced) or from the plate files of a project.
	byIndex := map[int]*Plate{}
	for i := range plates {
		byIndex[plates[i].Index] = &plates[i]
	}
	for name := range files {
		if mm := platePngRe.FindStringSubmatch(name); mm != nil {
			i, _ := strconv.Atoi(mm[1])
			if byIndex[i] == nil {
				plates = append(plates, Plate{Index: i})
				byIndex[i] = &plates[len(plates)-1]
			}
		}
	}
	sort.Slice(plates, func(a, b int) bool { return plates[a].Index < plates[b].Index })
	for i := range plates {
		p := &plates[i]
		if n, ok := names[p.Index]; ok {
			if p.Name == "" {
				p.Name = n.name
			}
			if len(p.Objects) == 0 {
				p.Objects = n.objects
			}
		}
		objects, footprint := readPlateJSON(read("Metadata/plate_"+strconv.Itoa(p.Index)+".json", 1<<20))
		if len(p.Objects) == 0 {
			p.Objects = objects
		}
		p.Footprint = footprint
		m.TimeS += p.TimeS
		m.WeightG += p.WeightG
		if n, ok := changes[p.Index]; ok {
			p.FilamentChanges = n
		}
		m.FilamentChanges += p.FilamentChanges
	}
	m.Plates = plates

	// Where the objects stand, to tell which other printers they fit on.
	if !m.Sliced && m.Bed != nil {
		if boxes, outlines, err := readLayout(files, *m.Bed, settings); err == nil {
			for i := range m.Plates {
				if b, ok := boxes[m.Plates[i].Index]; ok {
					m.Plates[i].Box = &b
				}
				m.Plates[i].Outlines = outlines[m.Plates[i].Index]
			}
			// A plate with objects but no picture is a plate too.
			for idx, b := range boxes {
				found := false
				for _, p := range m.Plates {
					found = found || p.Index == idx
				}
				if !found {
					b := b
					m.Plates = append(m.Plates, Plate{Index: idx, Name: names[idx].name, Objects: names[idx].objects, Box: &b, Outlines: outlines[idx]})
				}
			}
			sort.Slice(m.Plates, func(a, b int) bool { return m.Plates[a].Index < m.Plates[b].Index })
			refineOutlines(files, settings, &m)
		}
	}

	var thumb []byte
	for _, name := range []string{"Metadata/plate_1.png", "Metadata/thumbnail.png", "Metadata/plate_1_small.png",
		"Metadata/top_1.png", "Auxiliaries/.thumbnails/thumbnail_middle.png"} {
		if b := read(name, 8<<20); len(b) > 0 {
			thumb = b
			break
		}
	}
	return m, thumb
}

var (
	appRe        = regexp.MustCompile(`<metadata name="Application">([^<]*)</metadata>`)
	orcaRe       = regexp.MustCompile(`<metadata name="OrcaSlicer">([^<]*)</metadata>`)
	plateGcodeRe = regexp.MustCompile(`^Metadata/plate_(\d+)\.gcode$`)
	platePngRe   = regexp.MustCompile(`^Metadata/plate_(\d+)\.png$`)
)

// IsGeometryOnly reports a 3MF without slicer settings (exported by a CAD program).
func (m Meta) IsGeometryOnly() bool {
	return !m.Sliced && m.PrinterModel == "" && m.App == "" && len(m.Plates) == 0
}

func readProjectSettings(m *Meta, b []byte) {
	var c map[string]any
	if json.Unmarshal(b, &c) != nil {
		return
	}
	str := func(k string) string {
		switch v := c[k].(type) {
		case string:
			return v
		case []any:
			if len(v) > 0 {
				if s, ok := v[0].(string); ok {
					return s
				}
			}
		}
		return ""
	}
	list := func(k string) []string {
		var out []string
		if v, ok := c[k].([]any); ok {
			for _, x := range v {
				s, _ := x.(string)
				out = append(out, s)
			}
		}
		return out
	}
	m.PrinterModel = str("printer_model")
	m.PrinterID = str("printer_settings_id")
	m.Nozzle, _ = strconv.ParseFloat(str("nozzle_diameter"), 64)
	m.LayerHeight, _ = strconv.ParseFloat(str("layer_height"), 64)
	m.PrintProfile = str("print_settings_id")
	for _, v := range list("inherits_group") {
		if v != "" {
			m.ProfileParents = list("inherits_group")
			break
		}
	}
	m.BedType = str("curr_bed_type")
	m.Nozzles = floats(list("nozzle_diameter"))
	if b, ok := bedBox(list("printable_area")); ok {
		m.Bed = &b
	}
	m.BuildHeight, _ = strconv.ParseFloat(str("printable_height"), 64)
	lists := map[string][]string{}
	for k := range c {
		if strings.HasSuffix(k, "_plate_temp") {
			lists[k] = list(k)
		}
	}
	m.PlateTemps = plateTemps(lists)
	for _, v := range list("physical_extruder_map") {
		n, err := strconv.Atoi(v)
		if err != nil {
			m.PhysicalExtruders = nil
			break
		}
		m.PhysicalExtruders = append(m.PhysicalExtruders, n)
	}
	if on := str("enable_prime_tower"); on == "1" || on == "true" {
		t := &Tower{X: floats(list("wipe_tower_x")), Y: floats(list("wipe_tower_y"))}
		t.Width, _ = strconv.ParseFloat(str("prime_tower_width"), 64)
		t.Brim, _ = strconv.ParseFloat(str("prime_tower_brim_width"), 64)
		t.Rib = ribTower(str("prime_tower_rib_wall"), str("wipe_tower_wall_type"))
		switch str("brim_type") {
		case "", "no_brim", "inner_only":
		default:
			t.PartBrim, _ = strconv.ParseFloat(str("brim_width"), 64)
		}
		if len(t.X) > 0 && len(t.X) == len(t.Y) {
			m.Tower = t
		}
	}
	types, colors, profiles := list("filament_type"), list("filament_colour"), list("filament_settings_id")
	for i, t := range types {
		f := Filament{Slot: i + 1, Type: t}
		if i < len(colors) {
			f.Color = strings.ToUpper(colors[i])
		}
		if i < len(profiles) {
			f.Profile = profiles[i]
		}
		m.Filaments = append(m.Filaments, f)
	}
}

// slice_info.config of a sliced 3MF.
type sliceInfo struct {
	Plates []struct {
		Meta []struct {
			Key   string `xml:"key,attr"`
			Value string `xml:"value,attr"`
		} `xml:"metadata"`
		Objects []struct {
			Name string `xml:"name,attr"`
		} `xml:"object"`
		Filaments []struct {
			ID    string `xml:"id,attr"`
			Type  string `xml:"type,attr"`
			Color string `xml:"color,attr"`
			UsedM string `xml:"used_m,attr"`
			UsedG string `xml:"used_g,attr"`
		} `xml:"filament"`
	} `xml:"plate"`
}

// intList reads "2 1" as [2 1]; nil when any item is not a number.
func intList(v string) []int {
	var out []int
	for _, f := range strings.Fields(v) {
		n, err := strconv.Atoi(f)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func readSliceInfo(b []byte) []Plate {
	if len(b) == 0 {
		return nil
	}
	var si sliceInfo
	if xml.Unmarshal(b, &si) != nil {
		return nil
	}
	var out []Plate
	for _, sp := range si.Plates {
		var p Plate
		for _, kv := range sp.Meta {
			switch kv.Key {
			case "index":
				p.Index, _ = strconv.Atoi(kv.Value)
			case "prediction":
				p.TimeS, _ = strconv.Atoi(kv.Value)
			case "weight":
				p.WeightG, _ = strconv.ParseFloat(kv.Value, 64)
			case "filament_maps":
				p.FilamentMaps = intList(kv.Value)
			}
		}
		for _, o := range sp.Objects {
			p.Objects = append(p.Objects, o.Name)
		}
		for _, f := range sp.Filaments {
			slot, _ := strconv.Atoi(f.ID)
			fl := Filament{Slot: slot, Type: f.Type, Color: strings.ToUpper(f.Color)}
			fl.UsedG, _ = strconv.ParseFloat(f.UsedG, 64)
			fl.UsedM, _ = strconv.ParseFloat(f.UsedM, 64)
			p.Filaments = append(p.Filaments, fl)
		}
		if p.Index > 0 {
			out = append(out, p)
		}
	}
	return out
}

// model_settings.config: plate names and the objects on each plate.
type modelSettings struct {
	Objects []struct {
		ID   string `xml:"id,attr"`
		Meta []struct {
			Key   string `xml:"key,attr"`
			Value string `xml:"value,attr"`
		} `xml:"metadata"`
	} `xml:"object"`
	Plates []struct {
		Meta []struct {
			Key   string `xml:"key,attr"`
			Value string `xml:"value,attr"`
		} `xml:"metadata"`
		Instances []struct {
			Meta []struct {
				Key   string `xml:"key,attr"`
				Value string `xml:"value,attr"`
			} `xml:"metadata"`
		} `xml:"model_instance"`
	} `xml:"plate"`
}

type plateNames struct {
	name    string
	objects []string
}

func readModelSettings(b []byte) map[int]plateNames {
	out := map[int]plateNames{}
	if len(b) == 0 {
		return out
	}
	var ms modelSettings
	if xml.Unmarshal(b, &ms) != nil {
		return out
	}
	objName := map[string]string{}
	for _, o := range ms.Objects {
		for _, kv := range o.Meta {
			if kv.Key == "name" {
				objName[o.ID] = kv.Value
			}
		}
	}
	for _, p := range ms.Plates {
		var idx int
		var pn plateNames
		for _, kv := range p.Meta {
			switch kv.Key {
			case "plater_id":
				idx, _ = strconv.Atoi(kv.Value)
			case "plater_name":
				pn.name = kv.Value
			}
		}
		seen := map[string]bool{}
		for _, in := range p.Instances {
			for _, kv := range in.Meta {
				if kv.Key == "object_id" {
					if n := objName[kv.Value]; n != "" && !seen[n] {
						seen[n] = true
						pn.objects = append(pn.objects, n)
					}
				}
			}
		}
		if idx > 0 {
			out[idx] = pn
		}
	}
	return out
}

// readPlateJSON reads Metadata/plate_N.json of a sliced 3MF: the object
// names and the box of everything printed (bbox_all, wipe tower included).
func readPlateJSON(b []byte) ([]string, *Box) {
	var pj struct {
		All     []float64 `json:"bbox_all"`
		Objects []struct {
			Name string `json:"name"`
		} `json:"bbox_objects"`
	}
	if len(b) == 0 || json.Unmarshal(b, &pj) != nil {
		return nil, nil
	}
	var all *Box
	if len(pj.All) == 4 && pj.All[2] > pj.All[0] && pj.All[3] > pj.All[1] {
		all = &Box{MinX: pj.All[0], MinY: pj.All[1], MaxX: pj.All[2], MaxY: pj.All[3]}
	}
	seen := map[string]bool{}
	var out []string
	for _, o := range pj.Objects {
		if o.Name != "" && !seen[o.Name] {
			seen[o.Name] = true
			out = append(out, o.Name)
		}
	}
	return out, all
}

// gcodeHead limits how much G-code is read. The whole file is read: Orca and
// Creality Print put the settings block at the end. The result is cached per
// file size and time, so each file is read once.
const gcodeHead = 1 << 30

var (
	kvRe   = regexp.MustCompile(`^;\s*([A-Za-z_][A-Za-z0-9_ \[\]()]*?)\s*[=:]\s*(.*)$`)
	timeRe = regexp.MustCompile(`(?:(\d+)d\s*)?(?:(\d+)h\s*)?(?:(\d+)m\s*)?(?:(\d+)s)?`)
)

// readGcode reads the comment header of G-code: printer, estimates, filaments
// and the largest embedded PNG thumbnail.
func readGcode(r io.Reader, limit int64) (Meta, []byte) {
	var m Meta
	kv := map[string]string{}
	var thumb, cur []byte
	var curSize int
	inThumb := false
	sc := bufio.NewScanner(io.LimitReader(r, limit))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	first := true
	var changes changeCounter
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		changes.line(line)
		if first {
			first = false
			if strings.Contains(line, "generated by") || strings.Contains(line, "Generated by") {
				m.App = strings.TrimSpace(line[strings.Index(strings.ToLower(line), "generated by")+len("generated by"):])
				if i := strings.Index(m.App, " on "); i > 0 {
					m.App = m.App[:i]
				}
			}
		}
		if !strings.HasPrefix(line, ";") {
			continue
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, ";"))
		if strings.HasPrefix(body, "thumbnail begin") || strings.HasPrefix(body, "thumbnail_PNG begin") {
			inThumb = true
			cur = cur[:0]
			if f := strings.Fields(body); len(f) >= 3 {
				if wh := strings.Split(f[2], "x"); len(wh) == 2 {
					curSize, _ = strconv.Atoi(wh[0])
				}
			}
			continue
		}
		if strings.HasPrefix(body, "thumbnail end") || strings.HasPrefix(body, "thumbnail_PNG end") {
			inThumb = false
			if png, err := base64.StdEncoding.DecodeString(string(cur)); err == nil && bytes.HasPrefix(png, []byte("\x89PNG")) {
				if thumb == nil || curSize >= thumbSize(thumb) {
					thumb = png
				}
			}
			continue
		}
		if inThumb {
			cur = append(cur, body...)
			continue
		}
		// Bambu Studio heads its G-code with "; BambuStudio 02.09.02.62".
		if m.App == "" && strings.HasPrefix(body, "BambuStudio ") {
			m.App = "BambuStudio-" + strings.TrimSpace(strings.TrimPrefix(body, "BambuStudio "))
		}
		if strings.Contains(body, "generated by") && m.App == "" {
			m.App = strings.TrimSpace(body[strings.Index(body, "generated by")+len("generated by"):])
			if i := strings.Index(m.App, " on "); i > 0 {
				m.App = m.App[:i]
			}
		}
		if mm := kvRe.FindStringSubmatch(line); mm != nil {
			k := strings.ToLower(strings.TrimSpace(mm[1]))
			if _, ok := kv[k]; !ok {
				kv[k] = strings.TrimSpace(mm[2])
			}
		}
	}
	m.FilamentChanges = changes.n
	m.PrinterModel = kv["printer_model"]
	m.PrinterID = kv["printer_settings_id"]
	m.Nozzle = firstFloat(kv["nozzle_diameter"])
	m.Nozzles = floats(splitList(kv["nozzle_diameter"]))
	m.BedType = kv["curr_bed_type"]
	lists := map[string][]string{}
	for k, v := range kv {
		if strings.HasSuffix(k, "_plate_temp") {
			lists[k] = splitList(v)
		}
	}
	m.PlateTemps = plateTemps(lists)
	m.LayerHeight = firstFloat(kv["layer_height"])
	m.PrintProfile = kv["print_settings_id"]
	for _, k := range []string{"estimated printing time (normal mode)", "model printing time", "total estimated time",
		"estimated printing time"} {
		if v, ok := kv[k]; ok {
			if s := parseDuration(v); s > 0 {
				m.TimeS = s
				break
			}
		}
	}
	m.WeightG = firstFloat(kv["total filament used [g]"])
	if m.WeightG == 0 {
		m.WeightG = firstFloat(kv["filament used [g]"])
	}
	types := splitList(kv["filament_type"])
	colors := splitList(kv["filament_colour"])
	used := splitList(kv["filament used [g]"])
	usedMM := splitList(kv["filament used [mm]"])
	for i, t := range types {
		f := Filament{Slot: i + 1, Type: t}
		if i < len(colors) {
			f.Color = strings.ToUpper(colors[i])
		}
		if i < len(used) {
			f.UsedG, _ = strconv.ParseFloat(used[i], 64)
		}
		// The length lets a printer's own count (Klipper) be turned into grams.
		if i < len(usedMM) {
			if mm, err := strconv.ParseFloat(usedMM[i], 64); err == nil {
				f.UsedM = mm / 1000
			}
		}
		m.Filaments = append(m.Filaments, f)
	}
	return m, thumb
}

// changeCounter counts filament changes in G-code: a tool command (T0, T1 H-1)
// for another filament than the one before. The first load is no change; the
// printers' own codes (T255, T1001, T65535 ...) are not filaments.
type changeCounter struct {
	cur int // filament now + 1, 0 before the first one
	n   int
}

func (c *changeCounter) line(line string) {
	// The start code of the A2L loads the first filament in an indented line.
	line = strings.TrimLeft(line, " \t")
	if len(line) < 2 || line[0] != 'T' || line[1] < '0' || line[1] > '9' {
		return
	}
	end := 1
	for end < len(line) && line[end] >= '0' && line[end] <= '9' {
		end++
	}
	if end < len(line) && line[end] != ' ' && line[end] != ';' {
		return
	}
	t, err := strconv.Atoi(line[1:end])
	if err != nil || t >= 255 {
		return
	}
	if c.cur != 0 && c.cur != t+1 {
		c.n++
	}
	c.cur = t + 1
}

// countChanges counts the filament changes of a G-code file.
func countChanges(r io.Reader) int {
	var c changeCounter
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		c.line(strings.TrimRight(sc.Text(), "\r"))
	}
	return c.n
}

// thumbSize is the width of a PNG (0 when unknown).
func thumbSize(png []byte) int {
	if len(png) < 24 {
		return 0
	}
	return int(png[16])<<24 | int(png[17])<<16 | int(png[18])<<8 | int(png[19])
}

// mergeGcode fills what the 3MF settings did not have from the G-code header.
func mergeGcode(m *Meta, g Meta) {
	if m.PrinterModel == "" {
		m.PrinterModel = g.PrinterModel
	}
	if m.PrinterID == "" {
		m.PrinterID = g.PrinterID
	}
	if m.Nozzle == 0 {
		m.Nozzle = g.Nozzle
	}
	if m.LayerHeight == 0 {
		m.LayerHeight = g.LayerHeight
	}
	if len(m.Filaments) == 0 {
		m.Filaments = g.Filaments
	}
	// The G-code names the slicer that made it; the project part keeps the
	// application that saved the project (an OrcaSlicer project sliced by
	// Bambu Studio still says OrcaSlicer there).
	if g.App != "" {
		m.App = g.App
	}
}

func splitList(s string) []string {
	if s == "" {
		return nil
	}
	sep := ";"
	if !strings.Contains(s, ";") {
		sep = ","
	}
	var out []string
	for _, p := range strings.Split(s, sep) {
		out = append(out, strings.Trim(strings.TrimSpace(p), `"`))
	}
	return out
}

func firstFloat(s string) float64 {
	l := splitList(s)
	if len(l) == 0 {
		return 0
	}
	f, _ := strconv.ParseFloat(l[0], 64)
	return f
}

// parseDuration reads "1h 0m 54s", "2d 3h 4m" or plain seconds.
func parseDuration(s string) int {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	mm := timeRe.FindStringSubmatch(strings.ReplaceAll(s, " ", ""))
	if mm == nil {
		return 0
	}
	mult := []int{86400, 3600, 60, 1}
	total := 0
	for i, v := range mm[1:] {
		if v != "" {
			n, _ := strconv.Atoi(v)
			total += n * mult[i]
		}
	}
	return total
}

// ribTower tells a rib wall prime tower from the project settings: Bambu
// Studio 2.09 writes prime_tower_rib_wall "1"/"0" (and no wall type), 2.08
// and OrcaSlicer write wipe_tower_wall_type "rib". The 2.09 key decides when
// it is there: that is what Bambu Studio reads.
func ribTower(ribWall, wallType string) bool {
	switch ribWall {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	return wallType == "rib"
}
