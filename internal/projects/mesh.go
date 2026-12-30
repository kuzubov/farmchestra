package projects

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The slicers slice a model with holes in its surface without a word (Bambu
// Studio 2.9 and OrcaSlicer 2.3 with 30 triangles missing: success, no
// warning), so the farm looks at the meshes itself. A closed surface uses
// every edge once in each direction; an edge used in one direction only is
// the border of a hole.

// MeshIssue is a printed part whose surface is not closed.
type MeshIssue struct {
	File   string `json:"-"` // model file inside the 3MF
	ID     string `json:"-"` // object id in it
	Name   string `json:"name"`
	Open   int    `json:"open"`    // edges at the border of a hole
	Turned int    `json:"turned"`  // edges between triangles facing opposite ways
	Holes  int    `json:"holes"`   // closed borders found
	CanFix bool   `json:"can_fix"` // every hole can be closed
	fill   [][3]int32
}

const (
	// maxMeshTriangles: bigger meshes are not checked (memory: about 60 bytes a triangle).
	maxMeshTriangles = 15_000_000
	// maxHoleEdges: a hole with a longer border is not closed by the farm (the
	// triangulation takes edges^3 steps).
	maxHoleEdges = 400
)

type mesh struct {
	v [][3]float32
	t [][3]int32
}

// scanMeshTags calls fn with every tag of a model file ("<vertex x=...>") and
// all bytes up to its end, so that a caller can copy the file.
func scanMeshTags(r io.Reader, fn func(raw, tag []byte) error) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		raw, err := br.ReadSlice('>')
		if errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("a tag is too long")
		}
		if err != nil && err != io.EOF {
			return err
		}
		tag := raw
		if i := bytes.LastIndexByte(raw, '<'); i >= 0 {
			tag = raw[i:]
		} else {
			tag = nil
		}
		if len(raw) > 0 {
			if ferr := fn(raw, tag); ferr != nil {
				return ferr
			}
		}
		if err == io.EOF {
			return nil
		}
	}
}

// tagAttr is the value of an attribute of a tag (nil when it has none).
func tagAttr(tag []byte, name string) []byte {
	for at := 0; ; {
		i := bytes.Index(tag[at:], []byte(name))
		if i < 0 {
			return nil
		}
		i += at
		at = i + len(name)
		if i == 0 || (tag[i-1] != ' ' && tag[i-1] != '\n' && tag[i-1] != '\t' && tag[i-1] != '\r') {
			continue
		}
		rest := bytes.TrimLeft(tag[at:], " ")
		if len(rest) < 2 || rest[0] != '=' {
			continue
		}
		rest = bytes.TrimLeft(rest[1:], " ")
		if len(rest) == 0 || (rest[0] != '"' && rest[0] != '\'') {
			continue
		}
		if j := bytes.IndexByte(rest[1:], rest[0]); j >= 0 {
			return rest[1 : 1+j]
		}
		return nil
	}
}

func isTag(tag []byte, name string) bool {
	if len(tag) < len(name)+2 || tag[0] != '<' || string(tag[1:1+len(name)]) != name {
		return false
	}
	c := tag[1+len(name)]
	return c == ' ' || c == '>' || c == '/' || c == '\n' || c == '\t' || c == '\r'
}

// printedMeshes are the meshes of the printed parts (no modifiers and other
// helpers): model file -> object id -> name.
func printedMeshes(files map[string]*zip.File, settings []byte) (map[string]map[string]string, error) {
	main := files[mainModel]
	if main == nil {
		return nil, fmt.Errorf("no %s", mainModel)
	}
	b, err := readZipFile(main)
	if err != nil {
		return nil, err
	}
	var mf modelFile
	if err := xml.Unmarshal(stripMeshes(b), &mf); err != nil {
		return nil, err
	}
	_, _, subtypes := plateMap(settings)
	names := objectNames(settings)
	out := map[string]map[string]string{}
	add := func(file, id, name string) {
		if out[file] == nil {
			out[file] = map[string]string{}
		}
		out[file][id] = name
	}
	built := map[string]bool{}
	for _, it := range mf.Build.Items {
		built[it.ObjectID] = true
	}
	for _, o := range mf.Resources.Objects {
		if !built[o.ID] {
			continue
		}
		if o.Components == nil {
			add(mainModel, o.ID, names[o.ID])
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
			add(file, c.ObjectID, names[o.ID])
		}
	}
	return out, nil
}

// objectNames reads the names of the objects from model_settings.config.
func objectNames(settings []byte) map[string]string {
	var c struct {
		Objects []struct {
			ID   string `xml:"id,attr"`
			Meta []struct {
				Key   string `xml:"key,attr"`
				Value string `xml:"value,attr"`
			} `xml:"metadata"`
		} `xml:"object"`
	}
	out := map[string]string{}
	if xml.Unmarshal(settings, &c) != nil {
		return out
	}
	for _, o := range c.Objects {
		for _, m := range o.Meta {
			if m.Key == "name" {
				out[o.ID] = m.Value
			}
		}
	}
	return out
}

// CheckMeshes looks for holes in the printed parts of a slicer project.
func CheckMeshes(file string) ([]MeshIssue, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	var settings []byte
	if f := files["Metadata/model_settings.config"]; f != nil {
		if settings, err = readZipFile(f); err != nil {
			return nil, err
		}
	}
	want, err := printedMeshes(files, settings)
	if err != nil {
		return nil, err
	}
	var names []string
	for f := range want {
		names = append(names, f)
	}
	slices.Sort(names)
	var out []MeshIssue
	for _, name := range names {
		f := files[name]
		if f == nil {
			continue
		}
		if err := readMeshes(f, want[name], func(id string, m *mesh) {
			if is := checkMesh(m); is != nil {
				is.File, is.ID, is.Name = name, id, want[name][id]
				out = append(out, *is)
			}
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

var errMeshTooBig = errors.New("the model is too big to check")

func readMeshes(f *zip.File, want map[string]string, done func(id string, m *mesh)) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	var cur *mesh
	id := ""
	num := func(tag []byte, k string) int32 {
		n, err := strconv.ParseInt(string(tagAttr(tag, k)), 10, 32)
		if err != nil {
			return -1
		}
		return int32(n)
	}
	return scanMeshTags(rc, func(_, tag []byte) error {
		switch {
		case isTag(tag, "object"):
			id = string(tagAttr(tag, "id"))
			cur = nil
			if _, ok := want[id]; ok {
				cur = &mesh{}
			}
		case cur == nil:
		case isTag(tag, "vertex"):
			var p [3]float32
			for i, k := range [3]string{"x", "y", "z"} {
				v, _ := strconv.ParseFloat(string(tagAttr(tag, k)), 32)
				p[i] = float32(v)
				if p[i] == 0 {
					p[i] = 0 // -0 and 0 are one place
				}
			}
			cur.v = append(cur.v, p)
		case isTag(tag, "triangle"):
			if len(cur.t) >= maxMeshTriangles {
				return errMeshTooBig
			}
			cur.t = append(cur.t, [3]int32{num(tag, "v1"), num(tag, "v2"), num(tag, "v3")})
		case bytes.HasPrefix(tag, []byte("</mesh")):
			done(id, cur)
			cur = nil
		}
		return nil
	})
}

// checkMesh finds the holes of a mesh and the triangles that close them; nil
// when it is closed.
func checkMesh(m *mesh) *MeshIssue {
	// One number for all vertices at the same place.
	at := make(map[[3]float32]int32, len(m.v))
	weld := make([]int32, len(m.v))
	for i, p := range m.v {
		w, ok := at[p]
		if !ok {
			w = int32(i)
			at[p] = w
		}
		weld[i] = w
	}
	at = nil
	// Every edge as low<<32 | high<<1 | direction, sorted: the uses of an edge
	// come one after another.
	keys := make([]uint64, 0, 3*len(m.t))
	for _, t := range m.t {
		var w [3]int32
		bad := false
		for i, v := range t {
			if v < 0 || int(v) >= len(weld) {
				bad = true
				break
			}
			w[i] = weld[v]
		}
		if bad || w[0] == w[1] || w[1] == w[2] || w[2] == w[0] {
			continue
		}
		for i := range w {
			a, b := uint64(w[i]), uint64(w[(i+1)%3])
			if a < b {
				keys = append(keys, a<<32|b<<1)
			} else {
				keys = append(keys, b<<32|a<<1|1)
			}
		}
	}
	slices.Sort(keys)
	is := MeshIssue{}
	next := map[int32][]int32{} // border edges, in the direction the missing triangles use
	for i := 0; i < len(keys); {
		j, back := i, 0
		for j < len(keys) && keys[j]>>1 == keys[i]>>1 {
			back += int(keys[j] & 1)
			j++
		}
		n := j - i
		d := n - 2*back // uses low->high minus high->low
		a, b := int32(keys[i]>>32), int32(keys[i]&0xffffffff>>1)
		if d != 0 {
			if n == 2 {
				is.Turned++
			} else {
				is.Open++
			}
			for ; d > 0; d-- {
				next[b] = append(next[b], a)
			}
			for ; d < 0; d++ {
				next[a] = append(next[a], b)
			}
		}
		i = j
	}
	if is.Open == 0 && is.Turned == 0 {
		return nil
	}
	if is.Turned > 0 {
		return &is // closing holes does not help triangles facing the wrong way
	}
	loops, ok := holeLoops(next)
	is.Holes, is.CanFix = len(loops), ok
	for _, l := range loops {
		if !is.CanFix {
			break
		}
		if len(l) > maxHoleEdges {
			is.CanFix = false
			break
		}
		is.fill = append(is.fill, fillLoop(m, l)...)
	}
	if !is.CanFix {
		is.fill = nil
	}
	return &is
}

// holeLoops walks the border edges into simple loops; ok is false when some
// edge is not part of one.
func holeLoops(next map[int32][]int32) ([][]int32, bool) {
	starts := make([]int32, 0, len(next))
	for v := range next {
		starts = append(starts, v)
	}
	slices.Sort(starts)
	var loops [][]int32
	for _, s := range starts {
		for len(next[s]) > 0 {
			path := []int32{s}
			pos := map[int32]int{s: 0}
			for len(path) > 0 {
				v := path[len(path)-1]
				l := next[v]
				if len(l) == 0 {
					if len(path) == 1 {
						break
					}
					return loops, false
				}
				w := l[len(l)-1]
				next[v] = l[:len(l)-1]
				if i, seen := pos[w]; seen {
					// A loop closes at w: cut it out, go on from w.
					loop := slices.Clone(path[i:])
					for _, x := range path[i+1:] {
						delete(pos, x)
					}
					path = path[:i+1]
					if len(loop) >= 3 {
						loops = append(loops, loop)
					}
					continue
				}
				pos[w] = len(path)
				path = append(path, w)
			}
		}
	}
	return loops, true
}

// fillLoop closes a hole with the triangles of the smallest total area.
func fillLoop(m *mesh, l []int32) [][3]int32 {
	n := len(l)
	cost := make([]float64, n*n)
	cut := make([]int, n*n)
	area := func(a, b, c int) float64 {
		p, q, r := m.v[l[a]], m.v[l[b]], m.v[l[c]]
		var u, v [3]float64
		for i := range u {
			u[i], v[i] = float64(q[i])-float64(p[i]), float64(r[i])-float64(p[i])
		}
		x, y, z := u[1]*v[2]-u[2]*v[1], u[2]*v[0]-u[0]*v[2], u[0]*v[1]-u[1]*v[0]
		return math.Sqrt(x*x+y*y+z*z) / 2
	}
	for span := 2; span < n; span++ {
		for i := 0; i+span < n; i++ {
			j := i + span
			best := math.Inf(1)
			for k := i + 1; k < j; k++ {
				if c := cost[i*n+k] + cost[k*n+j] + area(i, k, j); c < best {
					best, cut[i*n+j] = c, k
				}
			}
			cost[i*n+j] = best
		}
	}
	var out [][3]int32
	var walk func(i, j int)
	walk = func(i, j int) {
		if j-i < 2 {
			return
		}
		k := cut[i*n+j]
		out = append(out, [3]int32{l[i], l[k], l[j]})
		walk(i, k)
		walk(k, j)
	}
	walk(0, n-1)
	return out
}

// closeHoles copies a model file with the triangles that close the holes of
// its objects (by object id) added; all else, painted colours too, stays.
func closeHoles(r io.Reader, w io.Writer, fill map[string][][3]int32) error {
	bw := bufio.NewWriterSize(w, 1<<20)
	id := ""
	err := scanMeshTags(r, func(raw, tag []byte) error {
		if isTag(tag, "object") {
			id = string(tagAttr(tag, "id"))
		}
		if bytes.HasPrefix(tag, []byte("</triangles")) && len(fill[id]) > 0 {
			if _, err := bw.Write(raw[:len(raw)-len(tag)]); err != nil {
				return err
			}
			for _, t := range fill[id] {
				fmt.Fprintf(bw, "<triangle v1=\"%d\" v2=\"%d\" v3=\"%d\"/>\n", t[0], t[1], t[2])
			}
			raw = tag
		}
		_, err := bw.Write(raw)
		return err
	})
	if err != nil {
		return err
	}
	return bw.Flush()
}
