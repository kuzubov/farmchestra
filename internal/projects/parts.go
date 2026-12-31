package projects

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/kuzubov/farmchestra/internal/store"
)

// A plate can be printed again without everything on it: when one of the
// things on it came out bad, only that one is made once more (see
// Changes.Parts). A thing is an object of the slicer project, or a group of
// parts of one object that stands apart from its other parts: a set of
// cutters is often one object with a part for every letter.

// ErrNoParts is returned when a plate cannot be printed in part.
var ErrNoParts = errors.New("the plate cannot be printed in part")

// partCell is the cell size, in millimetres, of the shapes in PlatePart.Rows.
const partCell = 1.0

// PlatePart is one thing on a plate that can be printed on its own.
type PlatePart struct {
	// Key names it within the plate, the same in every slicer project made
	// with the same names; Label is the name for people, Name the slicer's.
	Key   string `json:"key"`
	Label string `json:"label"`
	Name  string `json:"name,omitempty"`
	// Share is its part of the material on the plate, 0..1.
	Share float64 `json:"share"`
	// Rows is its shape from above in cells of 1 mm: row, first and last
	// column of every run, three numbers each, from the front left corner of
	// the bed. Empty when the shape is not known.
	Rows []int `json:"rows,omitempty"`

	items  []int           // build items of a whole object
	object string          // the object its parts are taken from
	parts  map[string]bool // the parts of object it is made of
}

// PlateParts are the things on a plate of a slicer project.
type PlateParts struct {
	BedW  float64     `json:"bed_w"`
	BedH  float64     `json:"bed_h"`
	Parts []PlatePart `json:"parts"`
}

// piece is a printed mesh on the plate, before pieces are put together.
type piece struct {
	id     string // part id
	name   string
	ground *ground
	volume float64
}

type partNames struct {
	Objects []struct {
		ID   string `xml:"id,attr"`
		Meta []struct {
			Key   string `xml:"key,attr"`
			Value string `xml:"value,attr"`
		} `xml:"metadata"`
		Parts []struct {
			ID   string `xml:"id,attr"`
			Meta []struct {
				Key   string `xml:"key,attr"`
				Value string `xml:"value,attr"`
			} `xml:"metadata"`
		} `xml:"part"`
	} `xml:"object"`
}

func openProject(file string) (*zip.ReadCloser, map[string]*zip.File, []byte, *modelFile, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	fail := func(err error) (*zip.ReadCloser, map[string]*zip.File, []byte, *modelFile, error) {
		zr.Close()
		return nil, nil, nil, nil, err
	}
	if files[mainModel] == nil || files[platesFile] == nil {
		return fail(fmt.Errorf("%w: it is no slicer project", ErrNoParts))
	}
	b, err := readZipFile(files[mainModel])
	if err != nil {
		return fail(err)
	}
	var mf modelFile
	if err := xml.Unmarshal(stripMeshes(b), &mf); err != nil {
		return fail(err)
	}
	settings, err := readZipFile(files[platesFile])
	if err != nil {
		return fail(err)
	}
	return zr, files, settings, &mf, nil
}

func readPartNames(settings []byte) (objects map[string]string, parts map[[2]string]string) {
	objects, parts = map[string]string{}, map[[2]string]string{}
	var c partNames
	if xml.Unmarshal(settings, &c) != nil {
		return objects, parts
	}
	for _, o := range c.Objects {
		for _, m := range o.Meta {
			if m.Key == "name" {
				objects[o.ID] = strings.TrimSpace(m.Value)
			}
		}
		for _, p := range o.Parts {
			for _, m := range p.Meta {
				if m.Key == "name" {
					parts[[2]string{o.ID, p.ID}] = strings.TrimSpace(m.Value)
				}
			}
		}
	}
	return objects, parts
}

// thingName is the name of an object with one part: the object's own, but for
// a letter ("cutter_14" with the only part "glyph_004D") the letter's.
func thingName(object, part string) string {
	if object == "" || glyphRe.MatchString(part) {
		return part
	}
	return object
}

// ReadPlateParts finds the things on a plate (from 1) of a slicer project.
func ReadPlateParts(file string, plate int) (*PlateParts, error) {
	meta, _ := Read(file)
	if meta.Bed == nil {
		return nil, fmt.Errorf("%w: the bed is not known", ErrNoParts)
	}
	zr, files, settings, mf, err := openProject(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return plateParts(files, settings, mf, *meta.Bed, plate)
}

func plateParts(files map[string]*zip.File, settings []byte, mf *modelFile, bed Box, plate int) (*PlateParts, error) {
	on, plates, subtypes := plateMap(settings)
	objectName, partName := readPartNames(settings)
	ox, oy := plateOrigin(plate-1, plates, bed.W(), bed.H())

	objects := map[string]int{}
	for i, o := range mf.Resources.Objects {
		objects[o.ID] = i
	}
	type item struct {
		index  int // build item
		object string
		pieces []*piece
	}
	type use struct {
		p *piece
		m matrix
	}
	var list []*item
	uses := map[meshRef][]use{}
	count := map[string]int{}
	for i, it := range mf.Build.Items {
		n := count[it.ObjectID]
		count[it.ObjectID]++
		oi, ok := objects[it.ObjectID]
		if !ok || on[instance{it.ObjectID, n}] != plate || it.Printable == "0" {
			continue
		}
		o := mf.Resources.Objects[oi]
		x := &item{index: i, object: o.ID}
		itm := parseMatrix(it.Transform)
		add := func(file, mesh, part string, m matrix) {
			p := &piece{id: part, name: partName[[2]string{o.ID, part}]}
			x.pieces = append(x.pieces, p)
			ref := meshRef{file, mesh}
			uses[ref] = append(uses[ref], use{p, m})
		}
		if o.Components == nil {
			add(mainModel, o.ID, o.ID, itm)
		} else {
			for _, c := range o.Components.List {
				if st := subtypes[[2]string{o.ID, c.ObjectID}]; st != "" && st != "normal_part" {
					continue
				}
				file := mainModel
				if c.Path != "" {
					file = strings.TrimPrefix(path.Clean(c.Path), "/")
				}
				add(file, c.ObjectID, c.ObjectID, parseMatrix(c.Transform).then(itm))
			}
		}
		if len(x.pieces) > 0 {
			list = append(list, x)
		}
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: the project has nothing on plate %d", ErrNoParts, plate)
	}
	want := map[string]map[string]string{}
	for ref := range uses {
		if want[ref.file] == nil {
			want[ref.file] = map[string]string{}
		}
		want[ref.file][ref.id] = ""
	}
	for file, ids := range want {
		f := files[file]
		if f == nil {
			continue
		}
		// A mesh that cannot be read has no shape: its object stays whole.
		_ = readMeshes(f, ids, func(id string, ms *mesh) {
			for _, u := range uses[meshRef{file, id}] {
				u.p.ground, u.p.volume = meshGround(ms, u.m, ox, oy), meshVolume(ms, u.m)
			}
		})
	}

	out := &PlateParts{BedW: round2(bed.W()), BedH: round2(bed.H())}
	total := 0.0
	seen := map[string]int{}
	put := func(name string, pieces []*piece, p PlatePart) {
		if name == "" {
			name = fmt.Sprintf("object %d", len(out.Parts)+1)
		}
		seen[name]++
		p.Key, p.Name, p.Label = name, name, PartLabel(name)
		if n := seen[name]; n > 1 {
			p.Key, p.Label = fmt.Sprintf("%s#%d", name, n), fmt.Sprintf("%s (%d)", p.Label, n)
		}
		var grounds []*ground
		for _, x := range pieces {
			p.Share += x.volume
			total += x.volume
			grounds = append(grounds, x.ground)
		}
		p.Rows = groundRows(grounds, bed)
		out.Parts = append(out.Parts, p)
	}
	for _, x := range list {
		groups := [][]*piece{x.pieces}
		if count[x.object] == 1 && ownIDs(x.pieces) { // the parts of an object placed twice are in both
			groups = apart(x.pieces)
		}
		if len(groups) == 1 {
			part := ""
			if len(x.pieces) == 1 {
				part = x.pieces[0].name
			}
			name := thingName(objectName[x.object], part)
			if name == "" {
				name = x.pieces[0].name
			}
			put(name, x.pieces, PlatePart{items: []int{x.index}})
			continue
		}
		for _, g := range groups {
			names := []string{}
			ids := map[string]bool{}
			for _, p := range g {
				ids[p.id] = true
				if p.name != "" && !slices.Contains(names, p.name) {
					names = append(names, p.name)
				}
			}
			put(strings.Join(names, " + "), g, PlatePart{object: x.object, parts: ids})
		}
	}
	for i := range out.Parts {
		if total > 0 {
			out.Parts[i].Share = math.Round(out.Parts[i].Share/total*10000) / 10000
		} else {
			out.Parts[i].Share = 1 / float64(len(out.Parts))
		}
	}
	return out, nil
}

// ownIDs tells whether every part has an id of its own, to take it out by.
func ownIDs(pieces []*piece) bool {
	seen := map[string]bool{}
	for _, p := range pieces {
		if seen[p.id] {
			return false
		}
		seen[p.id] = true
	}
	return true
}

// apart groups the parts of an object that touch each other seen from above:
// each group can be printed without the others. A part whose shape is not
// known keeps all of them together.
func apart(pieces []*piece) [][]*piece {
	group := make([]int, len(pieces))
	for i, p := range pieces {
		if p.ground == nil {
			return [][]*piece{pieces}
		}
		group[i] = i
	}
	for i := range pieces {
		for j := i + 1; j < len(pieces); j++ {
			if group[i] != group[j] && pieces[i].ground.touches(pieces[j].ground) {
				from, to := group[j], group[i]
				for k := range group {
					if group[k] == from {
						group[k] = to
					}
				}
			}
		}
	}
	var out [][]*piece
	at := map[int]int{}
	for i, p := range pieces {
		n, ok := at[group[i]]
		if !ok {
			n = len(out)
			at[group[i]] = n
			out = append(out, nil)
		}
		out[n] = append(out[n], p)
	}
	return out
}

// touches tells whether two shadows share a cell.
func (g *ground) touches(o *ground) bool {
	dx := int(math.Round((o.x0 - g.x0) / groundCell))
	dy := int(math.Round((o.y0 - g.y0) / groundCell))
	for row := max(0, dy); row < min(g.h, dy+o.h); row++ {
		for c := max(0, dx); c < min(g.w, dx+o.w); c++ {
			if g.cells[row*g.w+c] && o.cells[(row-dy)*o.w+c-dx] {
				return true
			}
		}
	}
	return false
}

// groundRows draws shadows as runs of cells of partCell (PlatePart.Rows).
func groundRows(list []*ground, bed Box) []int {
	w, h := int(math.Ceil(bed.W()/partCell)), int(math.Ceil(bed.H()/partCell))
	if w <= 0 || h <= 0 || w > 2000 || h > 2000 {
		return nil
	}
	cells := make([]bool, w*h)
	for _, g := range list {
		if g == nil {
			return nil
		}
		for row := range g.h {
			y := int(math.Floor((g.y0 + (float64(row)+0.5)*groundCell - bed.MinY) / partCell))
			if y < 0 || y >= h {
				continue
			}
			for c := range g.w {
				if !g.cells[row*g.w+c] {
					continue
				}
				if x := int(math.Floor((g.x0 + (float64(c)+0.5)*groundCell - bed.MinX) / partCell)); x >= 0 && x < w {
					cells[y*w+x] = true
				}
			}
		}
	}
	var out []int
	for y := range h {
		for x := 0; x < w; x++ {
			if !cells[y*w+x] {
				continue
			}
			from := x
			for x+1 < w && cells[y*w+x+1] {
				x++
			}
			out = append(out, y, from, x)
		}
	}
	return out
}

// meshVolume is the volume of a placed mesh in cubic millimetres.
func meshVolume(ms *mesh, mx matrix) float64 {
	sum := 0.0
	for _, t := range ms.t {
		var p [3][3]float64
		for i, n := range t {
			if n < 0 || int(n) >= len(ms.v) {
				return 0
			}
			v := ms.v[n]
			p[i][0], p[i][1], p[i][2] = mx.apply(float64(v[0]), float64(v[1]), float64(v[2]))
		}
		// Measured from a corner of the mesh, not from far away: less rounding.
		o := [3]float64{}
		o[0], o[1], o[2] = mx.apply(float64(ms.v[0][0]), float64(ms.v[0][1]), float64(ms.v[0][2]))
		for i := range p {
			for k := range o {
				p[i][k] -= o[k]
			}
		}
		a, b, c := p[0], p[1], p[2]
		sum += (a[0]*(b[1]*c[2]-b[2]*c[1]) + a[1]*(b[2]*c[0]-b[0]*c[2]) + a[2]*(b[0]*c[1]-b[1]*c[0])) / 6
	}
	return math.Abs(sum)
}

var (
	glyphRe     = regexp.MustCompile(`(?i)^(?:glyph|uni|char|u\+)[_ -]?([0-9a-f]{4,6})$`)
	modelFileRe = regexp.MustCompile(`(?i)\.(stl|3mf|step|stp|obj|amf)$`)
)

// PartLabel is a slicer name for people: the file ending is left out, and a
// character code of a font ("glyph_0058") is shown as its character.
func PartLabel(name string) string {
	one := func(s string) string {
		s = modelFileRe.ReplaceAllString(strings.TrimSpace(s), "")
		if m := glyphRe.FindStringSubmatch(s); m != nil {
			if n, err := strconv.ParseInt(m[1], 16, 32); err == nil && n > ' ' && unicode.IsGraphic(rune(n)) {
				return string(rune(n))
			}
		}
		return s
	}
	list := strings.Split(name, " + ")
	for i := range list {
		list[i] = one(list[i])
	}
	return strings.Join(list, " + ")
}

// PlateLabels lists the names of the things on every plate, for finding the
// plate of one: only the names are read, not the shapes.
func PlateLabels(file string) (map[int][]string, error) {
	zr, _, settings, mf, err := openProject(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	on, _, subtypes := plateMap(settings)
	objectName, partName := readPartNames(settings)
	objects := map[string]int{}
	for i, o := range mf.Resources.Objects {
		objects[o.ID] = i
	}
	out := map[int][]string{}
	count := map[string]int{}
	for _, it := range mf.Build.Items {
		n := count[it.ObjectID]
		count[it.ObjectID]++
		oi, ok := objects[it.ObjectID]
		plate := on[instance{it.ObjectID, n}]
		if !ok || plate == 0 {
			continue
		}
		o := mf.Resources.Objects[oi]
		var names []string
		if o.Components != nil {
			for _, c := range o.Components.List {
				k := [2]string{o.ID, c.ObjectID}
				if st := subtypes[k]; (st == "" || st == "normal_part") && partName[k] != "" {
					names = append(names, partName[k])
				}
			}
		}
		if len(names) < 2 {
			part := ""
			if len(names) == 1 {
				part = names[0]
			}
			names = []string{thingName(objectName[o.ID], part)}
		}
		for _, s := range names {
			if s != "" {
				out[plate] = append(out[plate], PartLabel(s))
			}
		}
	}
	return out, nil
}

var (
	printableRe   = regexp.MustCompile(`\s+printable="[^"]*"`)
	configPartRe  = regexp.MustCompile(`(?s)[ \t]*<part\b[^>]*?\bid="([^"]*)"[^>]*>.*?</part>[ \t]*\r?\n?`)
	componentRe   = regexp.MustCompile(`(?s)[ \t]*<component\b[^>]*?/>[ \t]*\r?\n?`)
	modelObjectRe = regexp.MustCompile(`(?s)<object\b[^>]*>.*?</object>`)
	objectIDRe    = regexp.MustCompile(`^<object\b[^>]*?\bid="([^"]*)"`)
)

// keepParts writes the project in to out with only the things keep (keys) on
// a plate. The others stay in the project: an object is marked as not to be
// printed, a part is taken out of its object. Everything kept stays where it
// was, with its modifiers.
func keepParts(in, out string, plate int, keep []string) error {
	pp, err := ReadPlateParts(in, plate)
	if err != nil {
		return err
	}
	left := map[string]bool{}
	for _, k := range keep {
		left[k] = true
	}
	drop := map[int]bool{}              // build items
	cut := map[string]map[string]bool{} // object -> parts taken out
	stays := map[string]bool{}          // objects with something left
	kept := 0
	for _, p := range pp.Parts {
		if left[p.Key] {
			kept++
			delete(left, p.Key)
			if p.object != "" {
				stays[p.object] = true
			}
			continue
		}
		for _, i := range p.items {
			drop[i] = true
		}
		if p.object != "" {
			if cut[p.object] == nil {
				cut[p.object] = map[string]bool{}
			}
			for id := range p.parts {
				cut[p.object][id] = true
			}
		}
	}
	for k := range left {
		return fmt.Errorf("%w: plate %d has no %q any more", ErrNoParts, plate, k)
	}
	if kept == 0 {
		return fmt.Errorf("%w: nothing is chosen", ErrNoParts)
	}
	parts, err := readParts(in)
	if err != nil {
		return err
	}
	model := string(parts.model)
	dropObject := map[string]bool{}
	for o := range cut {
		if !stays[o] { // all of it goes: the object itself
			dropObject[o] = true
			delete(cut, o)
		}
	}
	n := -1
	model = buildItemRe.ReplaceAllStringFunc(model, func(s string) string {
		n++
		m := itemObjectRe.FindStringSubmatch(s)
		if !drop[n] && (m == nil || !dropObject[m[1]]) {
			return s
		}
		s = printableRe.ReplaceAllString(s, "")
		return "<item printable=\"0\"" + strings.TrimPrefix(s, "<item")
	})
	settings := string(parts.plates)
	if len(cut) > 0 {
		missing := 0
		for _, ids := range cut {
			missing += 2 * len(ids)
		}
		model = modelObjectRe.ReplaceAllStringFunc(model, func(s string) string {
			m := objectIDRe.FindStringSubmatch(s)
			if m == nil || cut[m[1]] == nil {
				return s
			}
			return componentRe.ReplaceAllStringFunc(s, func(c string) string {
				if id := itemObjectRe.FindStringSubmatch(c); id != nil && cut[m[1]][id[1]] {
					missing--
					return ""
				}
				return c
			})
		})
		settings = configObjectRe.ReplaceAllStringFunc(settings, func(s string) string {
			m := configObjectRe.FindStringSubmatch(s)
			if m == nil || cut[m[1]] == nil {
				return s
			}
			return configPartRe.ReplaceAllStringFunc(s, func(c string) string {
				if id := configPartRe.FindStringSubmatch(c); id != nil && cut[m[1]][id[1]] {
					missing--
					return ""
				}
				return c
			})
		})
		if missing != 0 {
			return fmt.Errorf("%w: the project is written in a way the farm does not know", ErrNoParts)
		}
	}
	return rewriteZip(in, out, map[string][]byte{mainModel: []byte(model), platesFile: []byte(settings)})
}

// PartsOf finds the things on a plate of a project file.
func (m *Manager) PartsOf(p *store.Project, f store.ProjectFile, plate int) (*PlateParts, error) {
	return ReadPlateParts(filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)), plate)
}

// LabelsOf lists the names of the things on every plate of a project file.
func (m *Manager) LabelsOf(p *store.Project, f store.ProjectFile) (map[int][]string, error) {
	return PlateLabels(filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)))
}

// checkParts makes sure that a print file for some of the things on a plate
// holds that plate and no other.
func checkParts(outs []Output, plate int) error {
	if len(outs) != 1 {
		return fmt.Errorf("the slicer made %d files for one plate", len(outs))
	}
	o := outs[0]
	if o.Plate == plate || slices.Equal(o.Meta.GcodePlates, []int{plate}) {
		return nil
	}
	return fmt.Errorf("the slicer did not slice plate %d", plate)
}
