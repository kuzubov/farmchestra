package projects

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Where the objects of a slicer project stand on its build plates. Bambu
// Studio and OrcaSlicer keep every plate of a project side by side in one
// space: plate i (0-based) starts at
//
//	x = (i % cols) * W * 1.2,   y = -(i / cols) * H * 1.2
//
// with W x H the printable area of the project's printer and cols the
// columns of the plate grid (see plateCols). An object's position is stored
// in that space. Moving a project to a printer with another bed size moves
// the plate origins but not the objects (the slicer does not move them), so
// the farm moves the objects itself (see shiftLayout).

// Box is an extent in millimetres: the printable area of a bed, or the
// footprint of the objects of a plate relative to the plate's own origin.
type Box struct {
	MinX float64 `json:"min_x"`
	MinY float64 `json:"min_y"`
	MaxX float64 `json:"max_x"`
	MaxY float64 `json:"max_y"`
	MaxZ float64 `json:"max_z,omitempty"`
}

// W and H are the sizes.
func (b Box) W() float64 { return b.MaxX - b.MinX }
func (b Box) H() float64 { return b.MaxY - b.MinY }

// plateGap is the gap between plates in the slicers' plate grid, as a part of the plate size.
const plateGap = 0.2

// plateCols is the number of columns of the plate grid for n plates (the
// slicers' compute_colum_count: round(sqrt(n)), one more when sqrt(n) is above it).
func plateCols(n int) int {
	if n < 1 {
		return 1
	}
	v := math.Sqrt(float64(n))
	r := math.Round(v)
	if v > r {
		return int(r) + 1
	}
	return int(r)
}

// plateOrigin is where plate i (0-based) of n starts, for a bed of w x h.
func plateOrigin(i, n int, w, h float64) (float64, float64) {
	cols := plateCols(n)
	return float64(i%cols) * w * (1 + plateGap), -float64(i/cols) * h * (1 + plateGap)
}

// bedBox is the extent of a printable_area setting ("0x0", "350x0", ...).
func bedBox(area []string) (Box, bool) {
	b := Box{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
	for _, pt := range area {
		xs, ys, ok := strings.Cut(strings.TrimSpace(pt), "x")
		if !ok {
			return Box{}, false
		}
		x, err1 := strconv.ParseFloat(xs, 64)
		y, err2 := strconv.ParseFloat(ys, 64)
		if err1 != nil || err2 != nil {
			return Box{}, false
		}
		b.MinX, b.MaxX = math.Min(b.MinX, x), math.Max(b.MaxX, x)
		b.MinY, b.MaxY = math.Min(b.MinY, y), math.Max(b.MaxY, y)
	}
	if len(area) < 3 || b.W() <= 0 || b.H() <= 0 {
		return Box{}, false
	}
	return b, true
}

// nozzleAreas are the parts of the bed each nozzle reaches, from an
// extruder_printable_area setting (one "0x0,325x0,325x320,0x320" per logical
// extruder; on the H2D the left nozzle does not reach the right edge and the
// right nozzle not the left edge). nil when the printer does not limit them.
func nozzleAreas(list []string) []Box {
	var out []Box
	for _, a := range list {
		b, ok := bedBox(strings.Split(a, ","))
		if !ok {
			return nil
		}
		out = append(out, b)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// commonArea is the part of the bed every nozzle reaches (ok false when none).
func commonArea(areas []Box) (Box, bool) {
	c := areas[0]
	for _, a := range areas[1:] {
		c.MinX, c.MinY = math.Max(c.MinX, a.MinX), math.Max(c.MinY, a.MinY)
		c.MaxX, c.MaxY = math.Min(c.MaxX, a.MaxX), math.Min(c.MaxY, a.MaxY)
	}
	return c, c.W() > 0 && c.H() > 0
}

// matrix is a 3MF transform: m00 m01 m02 m10 m11 m12 m20 m21 m22 m30 m31 m32,
// applied to row vectors (x' = x*m00 + y*m10 + z*m20 + m30).
type matrix [12]float64

var identity = matrix{1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0}

func parseMatrix(s string) matrix {
	f := strings.Fields(s)
	if len(f) != 12 {
		return identity
	}
	var m matrix
	for i, v := range f {
		x, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return identity
		}
		m[i] = x
	}
	return m
}

func (m matrix) apply(x, y, z float64) (float64, float64, float64) {
	return x*m[0] + y*m[3] + z*m[6] + m[9],
		x*m[1] + y*m[4] + z*m[7] + m[10],
		x*m[2] + y*m[5] + z*m[8] + m[11]
}

// then is m followed by n.
func (m matrix) then(n matrix) matrix {
	var r matrix
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i*3+j] = m[i*3]*n[j] + m[i*3+1]*n[3+j] + m[i*3+2]*n[6+j]
		}
	}
	for j := 0; j < 3; j++ {
		r[9+j] = m[9]*n[j] + m[10]*n[3+j] + m[11]*n[6+j] + n[9+j]
	}
	return r
}

// model_settings.config: parts (their kind) and the objects on each plate.
type layoutSettings struct {
	Objects []struct {
		ID    string `xml:"id,attr"`
		Parts []struct {
			ID      string `xml:"id,attr"`
			Subtype string `xml:"subtype,attr"`
		} `xml:"part"`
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

// instance names one placed copy of an object: the object id and the number
// of its build item among the items of that object.
type instance struct {
	object string
	n      int
}

// plateMap reads which plate (1-based) every instance is on, and the number
// of plates. Without plates everything is on plate 1.
func plateMap(b []byte) (map[instance]int, int, map[[2]string]string) {
	on := map[instance]int{}
	subtypes := map[[2]string]string{}
	var ms layoutSettings
	if len(b) == 0 || xml.Unmarshal(b, &ms) != nil {
		return on, 1, subtypes
	}
	for _, o := range ms.Objects {
		for _, p := range o.Parts {
			subtypes[[2]string{o.ID, p.ID}] = p.Subtype
		}
	}
	for i, p := range ms.Plates {
		idx := i + 1
		for _, kv := range p.Meta {
			if kv.Key == "plater_id" {
				if n, err := strconv.Atoi(kv.Value); err == nil && n > 0 {
					idx = n
				}
			}
		}
		for _, in := range p.Instances {
			var obj string
			n := 0
			for _, kv := range in.Meta {
				switch kv.Key {
				case "object_id":
					obj = kv.Value
				case "instance_id":
					n, _ = strconv.Atoi(kv.Value)
				}
			}
			if obj != "" {
				on[instance{obj, n}] = idx
			}
		}
	}
	n := len(ms.Plates)
	if n == 0 {
		n = 1
	}
	return on, n, subtypes
}

// meshRef names a mesh: the model file and the object id in it.
type meshRef struct {
	file string
	id   string
}

// placed is a mesh placed on a plate with its full transform.
type placed struct {
	plate int
	m     matrix
	id    int // one per placed mesh, for its outline
}

// modelFile is what the farm reads from a 3MF model file.
type modelFile struct {
	Resources struct {
		Objects []struct {
			ID         string `xml:"id,attr"`
			Components *struct {
				List []struct {
					Path      string `xml:"path,attr"`
					ObjectID  string `xml:"objectid,attr"`
					Transform string `xml:"transform,attr"`
				} `xml:"component"`
			} `xml:"components"`
			Mesh *struct{} `xml:"mesh"`
		} `xml:"object"`
	} `xml:"resources"`
	Build struct {
		Items []struct {
			ObjectID  string `xml:"objectid,attr"`
			Transform string `xml:"transform,attr"`
			Printable string `xml:"printable,attr"`
		} `xml:"item"`
	} `xml:"build"`
}

const mainModel = "3D/3dmodel.model"

// readLayout finds the footprint of the printed parts (modifiers and other
// helper parts left out) of every plate, relative to the plate's origin, for
// a bed of size bed. Plates without objects are left out.
func readLayout(files map[string]*zip.File, bed Box, settings []byte) (map[int]Box, map[int][]Outline, error) {
	byFile, plateOf, plates, err := placedMeshes(files, settings)
	if err != nil {
		return nil, nil, err
	}
	boxes := map[int]*Box{}
	// The ground points of every placed mesh on a 0.2 mm grid, for its outline.
	ground := make([]map[[2]int32]bool, len(plateOf))
	for file, ids := range byFile {
		f := files[file]
		if f == nil {
			return nil, nil, fmt.Errorf("no %s", file)
		}
		if err := scanVertices(f, ids, func(pl placed, x, y, z float64) {
			x, y, z = pl.m.apply(x, y, z)
			ox, oy := plateOrigin(pl.plate-1, plates, bed.W(), bed.H())
			x, y = x-ox, y-oy
			bx := boxes[pl.plate]
			if bx == nil {
				bx = &Box{MinX: x, MaxX: x, MinY: y, MaxY: y, MaxZ: z}
				boxes[pl.plate] = bx
			}
			bx.MinX, bx.MaxX = math.Min(bx.MinX, x), math.Max(bx.MaxX, x)
			bx.MinY, bx.MaxY = math.Min(bx.MinY, y), math.Max(bx.MaxY, y)
			bx.MaxZ = math.Max(bx.MaxZ, z)
			g := ground[pl.id]
			if g == nil {
				g = map[[2]int32]bool{}
				ground[pl.id] = g
			}
			g[[2]int32{int32(math.Round(x * 5)), int32(math.Round(y * 5))}] = true
		}); err != nil {
			return nil, nil, err
		}
	}
	out := map[int]Box{}
	for i, b := range boxes {
		out[i] = Box{MinX: round2(b.MinX), MinY: round2(b.MinY), MaxX: round2(b.MaxX), MaxY: round2(b.MaxY), MaxZ: round2(b.MaxZ)}
	}
	outlines := map[int][]Outline{}
	for id, g := range ground {
		if len(g) == 0 {
			continue
		}
		pts := make([]Pt, 0, len(g))
		for k := range g {
			pts = append(pts, Pt{float64(k[0]) / 5, float64(k[1]) / 5})
		}
		outlines[plateOf[id]] = append(outlines[plateOf[id]], Outline{Hull: convexHull(pts), id: id})
	}
	return out, outlines, nil
}

// placedMeshes finds every printed mesh (by model file and object id) with the
// plates and transforms it is placed with, the plate of every placed mesh and
// the number of plates.
func placedMeshes(files map[string]*zip.File, settings []byte) (map[string]map[string][]placed, []int, int, error) {
	main := files[mainModel]
	if main == nil {
		return nil, nil, 0, fmt.Errorf("no %s", mainModel)
	}
	b, err := readZipFile(main)
	if err != nil {
		return nil, nil, 0, err
	}
	var mf modelFile
	if err := xml.Unmarshal(stripMeshes(b), &mf); err != nil {
		return nil, nil, 0, fmt.Errorf("%s: %w", mainModel, err)
	}
	on, plates, subtypes := plateMap(settings)

	uses := map[meshRef][]placed{}
	objects := map[string]int{}
	for i, o := range mf.Resources.Objects {
		objects[o.ID] = i
	}
	count := map[string]int{}
	var plateOf []int // plate of every placed mesh
	for _, it := range mf.Build.Items {
		n := count[it.ObjectID]
		count[it.ObjectID]++
		plate, ok := on[instance{it.ObjectID, n}]
		if !ok {
			if len(on) > 0 {
				continue // not on any plate
			}
			plate = 1
		}
		oi, ok := objects[it.ObjectID]
		if !ok {
			continue
		}
		o := mf.Resources.Objects[oi]
		itm := parseMatrix(it.Transform)
		if o.Components == nil {
			uses[meshRef{mainModel, o.ID}] = append(uses[meshRef{mainModel, o.ID}], placed{plate, itm, len(plateOf)})
			plateOf = append(plateOf, plate)
			continue
		}
		for _, c := range o.Components.List {
			if st := subtypes[[2]string{o.ID, c.ObjectID}]; st != "" && st != "normal_part" {
				continue
			}
			file := mainModel
			if c.Path != "" {
				file = strings.TrimPrefix(path.Clean(c.Path), "/")
			}
			ref := meshRef{file, c.ObjectID}
			uses[ref] = append(uses[ref], placed{plate, parseMatrix(c.Transform).then(itm), len(plateOf)})
			plateOf = append(plateOf, plate)
		}
	}

	byFile := map[string]map[string][]placed{}
	for ref, list := range uses {
		if byFile[ref.file] == nil {
			byFile[ref.file] = map[string][]placed{}
		}
		byFile[ref.file][ref.id] = list
	}
	return byFile, plateOf, plates, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

var meshRe = regexp.MustCompile(`(?s)<mesh>.*?</mesh>`)

// stripMeshes drops mesh data so a model file with meshes inside reads fast.
func stripMeshes(b []byte) []byte { return meshRe.ReplaceAll(b, []byte("<mesh/>")) }

// scanVertices streams the vertices of the wanted objects of a model file.
func scanVertices(f *zip.File, want map[string][]placed, fn func(placed, float64, float64, float64)) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var cur []placed
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "object":
			cur = nil
			for _, a := range se.Attr {
				if a.Name.Local == "id" {
					cur = want[a.Value]
				}
			}
		case "vertex":
			if len(cur) == 0 {
				continue
			}
			var x, y, z float64
			for _, a := range se.Attr {
				v, _ := strconv.ParseFloat(a.Value, 64)
				switch a.Name.Local {
				case "x":
					x = v
				case "y":
					y = v
				case "z":
					z = v
				}
			}
			for _, pl := range cur {
				fn(pl, x, y, z)
			}
		}
	}
}

// Fits tells whether the footprint of a plate, laid out for the bed from,
// stands inside the box to once the plate is centred on it (see centreShift);
// height is the printer's build height (0 = not checked).
func Fits(plate, from, to Box, height float64) bool {
	dx, dy := centreShift(from, to)
	const tol = 0.05
	return plate.MinX+dx >= to.MinX-tol && plate.MaxX+dx <= to.MaxX+tol &&
		plate.MinY+dy >= to.MinY-tol && plate.MaxY+dy <= to.MaxY+tol &&
		(height <= 0 || plate.MaxZ <= height+tol)
}

// fitShift is how far to move a layout made for bed from so that every plate
// box stands inside to: as near to the centred place (centreShift) as the
// plates allow. ok is false when no shift puts them all inside.
func fitShift(boxes []Box, from, to Box, height float64) (dx, dy float64, ok bool) {
	dx, dy = centreShift(from, to)
	return fitShiftNear(boxes, to, height, dx, dy)
}

// fitShiftNear is how far to move the plate boxes so that every one stands
// inside to, as near to the shift dx, dy as they allow.
func fitShiftNear(boxes []Box, to Box, height, dx, dy float64) (float64, float64, bool) {
	const tol = 0.05
	loX, hiX, loY, hiY := math.Inf(-1), math.Inf(1), math.Inf(-1), math.Inf(1)
	for _, b := range boxes {
		if height > 0 && b.MaxZ > height+tol {
			return 0, 0, false
		}
		loX, hiX = math.Max(loX, to.MinX-b.MinX), math.Min(hiX, to.MaxX-b.MaxX)
		loY, hiY = math.Max(loY, to.MinY-b.MinY), math.Min(hiY, to.MaxY-b.MaxY)
	}
	if loX > hiX+tol || loY > hiY+tol {
		return 0, 0, false
	}
	clamp := func(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
	return clamp(dx, loX, hiX), clamp(dy, loY, hiY), true
}

// centreShift moves a layout made for bed from to the same place relative to
// the centre of bed to.
func centreShift(from, to Box) (float64, float64) {
	return (to.MinX + to.MaxX - from.MinX - from.MaxX) / 2, (to.MinY + to.MaxY - from.MinY - from.MaxY) / 2
}

var buildItemRe = regexp.MustCompile(`<item\s[^>]*>`)
var transformAttrRe = regexp.MustCompile(`transform="([^"]*)"`)
var objectIDAttrRe = regexp.MustCompile(`objectid="([^"]*)"`)

// shiftLayout moves every placed object of a project made for bed from so
// that it stands on bed to the way it stood on from: each plate keeps its
// layout, centred on the new bed, at the new plate origin. model is the main
// model file, settings model_settings.config. dx, dy move the layout on the
// bed (centreShift, or fitShift when the nozzles do not reach the whole bed).
func shiftLayout(model, settings []byte, from, to Box, dx, dy float64) []byte {
	on, plates, _ := plateMap(settings)
	count := map[string]int{}
	return buildItemRe.ReplaceAllFunc(model, func(item []byte) []byte {
		m := objectIDAttrRe.FindSubmatch(item)
		if m == nil {
			return item
		}
		obj := string(m[1])
		n := count[obj]
		count[obj]++
		plate, ok := on[instance{obj, n}]
		if !ok {
			plate = 1
		}
		ox, oy := plateOrigin(plate-1, plates, from.W(), from.H())
		nx, ny := plateOrigin(plate-1, plates, to.W(), to.H())
		sx, sy := nx-ox+dx, ny-oy+dy
		if sx == 0 && sy == 0 {
			return item
		}
		t := identity
		if tm := transformAttrRe.FindSubmatch(item); tm != nil {
			t = parseMatrix(string(tm[1]))
		}
		t[9] += sx
		t[10] += sy
		parts := make([]string, 12)
		for i, v := range t {
			parts[i] = strconv.FormatFloat(v, 'g', -1, 64)
		}
		attr := []byte(`transform="` + strings.Join(parts, " ") + `"`)
		if transformAttrRe.Match(item) {
			return transformAttrRe.ReplaceAllLiteral(item, attr)
		}
		end := len(item) - 1
		if item[end-1] == '/' {
			end--
		}
		return append(append(append([]byte{}, item[:end]...), append([]byte(" "), attr...)...), item[end:]...)
	})
}
