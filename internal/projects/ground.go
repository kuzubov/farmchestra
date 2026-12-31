package projects

import (
	"archive/zip"
	"math"
)

// Outline is where a placed part stands on its plate, seen from above.
type Outline struct {
	Hull []Pt // the convex hull, counterclockwise
	// ground is the real shape with its openings. It is read only for parts
	// whose hull is in the way of the wipe tower (nil = only the hull is known).
	ground *ground
	id     int // the placed mesh, see placed
}

// groundCell is the cell size of a ground in millimetres.
const groundCell = 0.5

// ground is the shadow of a part on the plate as a grid of cells: every cell a
// triangle touches is taken, so the part is never smaller here than it is.
type ground struct {
	x0, y0 float64
	w, h   int
	cells  []bool
}

func newGround(minX, minY, maxX, maxY float64) *ground {
	g := &ground{x0: math.Floor(minX/groundCell) * groundCell, y0: math.Floor(minY/groundCell) * groundCell}
	g.w = int((maxX-g.x0)/groundCell) + 1
	g.h = int((maxY-g.y0)/groundCell) + 1
	g.cells = make([]bool, g.w*g.h)
	return g
}

// cell is the column or row of a distance from the grid's origin, inside 0..n-1.
func cell(d float64, n int) int { return max(0, min(n-1, int(math.Floor(d/groundCell)))) }

// add takes the cells a triangle touches: for every row the part of the
// triangle inside that row, from its leftmost to its rightmost point.
func (g *ground) add(t [3]Pt) {
	lo := cell(min(t[0].Y, t[1].Y, t[2].Y)-g.y0, g.h)
	hi := cell(max(t[0].Y, t[1].Y, t[2].Y)-g.y0, g.h)
	for row := lo; row <= hi; row++ {
		y0 := g.y0 + float64(row)*groundCell
		y1 := y0 + groundCell
		minX, maxX := math.Inf(1), math.Inf(-1)
		for i := range t {
			a, b := t[i], t[(i+1)%3]
			if a.Y > b.Y {
				a, b = b, a
			}
			if b.Y < y0 || a.Y > y1 {
				continue
			}
			xa, xb := a.X, b.X
			if d := b.Y - a.Y; d > 0 {
				xa = a.X + (b.X-a.X)*math.Max(0, (y0-a.Y)/d)
				xb = a.X + (b.X-a.X)*math.Min(1, (y1-a.Y)/d)
			}
			minX, maxX = min(minX, xa, xb), max(maxX, xa, xb)
		}
		if minX > maxX {
			continue
		}
		for c, last := cell(minX-g.x0, g.w), cell(maxX-g.x0, g.w); c <= last; c++ {
			g.cells[row*g.w+c] = true
		}
	}
}

// gap is the distance between a box and the part, 0 when they touch or
// overlap; enough when the part is not nearer than that.
func (g *ground) gap(r Box, enough float64) float64 {
	best := enough
	c0 := max(0, int(math.Floor((r.MinX-enough-g.x0)/groundCell)))
	c1 := min(g.w-1, int(math.Floor((r.MaxX+enough-g.x0)/groundCell)))
	r0 := max(0, int(math.Floor((r.MinY-enough-g.y0)/groundCell)))
	r1 := min(g.h-1, int(math.Floor((r.MaxY+enough-g.y0)/groundCell)))
	for row := r0; row <= r1; row++ {
		y := g.y0 + float64(row)*groundCell
		dy := max(0, y-r.MaxY, r.MinY-y-groundCell)
		for c := c0; c <= c1; c++ {
			if !g.cells[row*g.w+c] {
				continue
			}
			x := g.x0 + float64(c)*groundCell
			dx := max(0, x-r.MaxX, r.MinX-x-groundCell)
			best = min(best, math.Hypot(dx, dy))
			if best == 0 {
				return 0
			}
		}
	}
	return best
}

// refineOutlines reads the real ground of the parts of every plate whose wipe
// tower is in the way by the hulls alone: a tower may stand in the opening of
// a frame. Parts that cannot be read keep their hull only.
func refineOutlines(files map[string]*zip.File, settings []byte, m *Meta) {
	suspect := map[int]bool{}
	for _, is := range TowerIssues(*m) {
		suspect[is.Plate] = true
	}
	if len(suspect) == 0 {
		return
	}
	byFile, plateOf, plates, err := placedMeshes(files, settings)
	if err != nil {
		return
	}
	grounds := make([]*ground, len(plateOf))
	for file, ids := range byFile {
		want := map[string]string{}
		for id, list := range ids {
			for _, pl := range list {
				if suspect[pl.plate] {
					want[id] = ""
				}
			}
		}
		if f := files[file]; f != nil && len(want) > 0 {
			// A mesh that fails to read has no ground: its hull counts.
			_ = readMeshes(f, want, func(id string, ms *mesh) {
				for _, pl := range ids[id] {
					if suspect[pl.plate] {
						ox, oy := plateOrigin(pl.plate-1, plates, m.Bed.W(), m.Bed.H())
						grounds[pl.id] = meshGround(ms, pl.m, ox, oy)
					}
				}
			})
		}
	}
	for i := range m.Plates {
		for j := range m.Plates[i].Outlines {
			o := &m.Plates[i].Outlines[j]
			o.ground = grounds[o.id]
		}
	}
}

// meshGround is the ground of a mesh placed with mx on the plate at ox, oy;
// nil when the mesh is empty, broken or far too wide for a printer.
func meshGround(ms *mesh, mx matrix, ox, oy float64) *ground {
	if len(ms.v) == 0 || len(ms.t) == 0 {
		return nil
	}
	pts := make([]Pt, len(ms.v))
	b := Box{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
	for i, v := range ms.v {
		x, y, _ := mx.apply(float64(v[0]), float64(v[1]), float64(v[2]))
		pts[i] = Pt{x - ox, y - oy}
		b.MinX, b.MaxX = min(b.MinX, pts[i].X), max(b.MaxX, pts[i].X)
		b.MinY, b.MaxY = min(b.MinY, pts[i].Y), max(b.MaxY, pts[i].Y)
	}
	const widest = 2000.0
	if !(b.W() <= widest && b.H() <= widest) {
		return nil
	}
	g := newGround(b.MinX, b.MinY, b.MaxX, b.MaxY)
	for _, t := range ms.t {
		var p [3]Pt
		for i, n := range t {
			if n < 0 || int(n) >= len(pts) {
				return nil
			}
			p[i] = pts[n]
		}
		g.add(p)
	}
	return g
}
