package projects

import (
	"fmt"
	"math"
	"sort"
)

// Tower is the wipe (prime) tower of a slicer project: per plate the
// position of its front left corner (wipe_tower_x/y, relative to the plate),
// its width and the width of its brim (-1 = the slicer decides).
type Tower struct {
	X     []float64 `json:"x"`
	Y     []float64 `json:"y"`
	Width float64   `json:"width"`
	Brim  float64   `json:"brim,omitempty"`
	// Rib: a rib wall tower (Bambu Studio 2), which grows with the print
	// height up to Width instead of being Width wide from the start.
	Rib bool `json:"rib,omitempty"`
	// PartBrim is the brim around the parts (0 = none or inside only).
	PartBrim float64 `json:"part_brim,omitempty"`
}

// TowerMargin is the gap a wipe tower (without its own brim) needs from the
// parts with their brim. Bambu Studio slicing on the command line (as the
// farm does) refuses a tower whose paths run into a part ("G-code conflicts
// ... move the wipe tower"); the two brims may overlap. The tower size here
// is an estimate, so a little room is kept: the farm's chuck files sliced
// with 6 mm and more, and were refused at 0 mm.
const TowerMargin = 3.0

// towerEdge keeps a suggested tower this far inside the bed.
const towerEdge = 5.0

// TowerIssue is a wipe tower too close to the parts of its plate.
type TowerIssue struct {
	Plate int `json:"plate"`
	// Problem: "overlap" (the tower stands on a part) or "too_close".
	Problem string  `json:"problem"`
	GapMM   float64 `json:"gap_mm"` // between the tower (without its brim) and the parts with theirs, 0 = overlap
	// Fix: set wipe_tower_x/y of the plate to FixX/FixY, or, when there is no
	// room on the bed, Disable the prime tower (enable_prime_tower = 0).
	FixX    float64 `json:"fix_x,omitempty"`
	FixY    float64 `json:"fix_y,omitempty"`
	Disable bool    `json:"disable,omitempty"`
	Text    string  `json:"text"`
}

// Pt is a point on the plate in millimetres.
type Pt struct{ X, Y float64 }

// towerGround is the estimated ground of a tower at x, y (its front left
// corner) for parts up to height h, and the width of its brim. Measured on
// Bambu Studio 2 rib towers (prime volume 45): 26 x 24 mm at 25 mm high
// without brim, about 50 x 46 mm plus an 8 mm brim at 220-240 mm.
func towerGround(t Tower, x, y, h float64) (Box, float64) {
	brim := t.Brim
	if brim < 0 {
		brim = math.Max(0, math.Min(8.5, (h-25)*0.4))
	}
	w, d := t.Width, math.Max(t.Width, 30)
	if t.Rib {
		w = math.Min(t.Width, 26+0.08*math.Max(0, h-25))
		d = w
	}
	return Box{MinX: x, MinY: y, MaxX: x + w, MaxY: y + d}, brim
}

// TowerIssues checks the wipe tower of every plate with parts of a project
// that uses more than one filament, against the outlines of the parts.
func TowerIssues(m Meta) []TowerIssue {
	t := m.Tower
	if t == nil || len(m.Filaments) < 2 || m.Bed == nil || t.Width <= 0 {
		return nil
	}
	var out []TowerIssue
	for _, p := range m.Plates {
		if p.Box == nil || p.Index < 1 {
			continue
		}
		i := p.Index - 1
		if i >= len(t.X) {
			i = len(t.X) - 1 // one position for all plates
		}
		x, y := t.X[i], t.Y[i]
		parts := p.Outlines
		if len(parts) == 0 {
			b := *p.Box
			parts = []Outline{{Hull: []Pt{{b.MinX, b.MinY}, {b.MaxX, b.MinY}, {b.MaxX, b.MaxY}, {b.MinX, b.MaxY}}}}
		}
		h := p.Box.MaxZ
		core, _ := towerGround(*t, x, y, h)
		g := partsGap(core, parts, TowerMargin+t.PartBrim) - t.PartBrim
		if g >= TowerMargin {
			continue
		}
		is := TowerIssue{Plate: p.Index, Problem: "too_close", GapMM: math.Round(math.Max(0, g)*10) / 10}
		if g <= 0 {
			is.Problem, is.GapMM = "overlap", 0
		}
		if fx, fy, ok := towerPlace(*m.Bed, *t, parts, x, y, h); ok {
			is.FixX, is.FixY = fx, fy
			is.Text = fmt.Sprintf("Plate %d: the wipe tower at X %.0f Y %.0f is %s the parts; the farm's slicer refuses it. "+
				"Move it to X %.0f Y %.0f (wipe_tower_x/wipe_tower_y).", p.Index, x, y, closeText(is), fx, fy)
		} else {
			is.Disable = true
			is.Text = fmt.Sprintf("Plate %d: the wipe tower at X %.0f Y %.0f is %s the parts and the bed has no room "+
				"for it; turn the prime tower off (enable_prime_tower = 0) or make the parts smaller.", p.Index, x, y, closeText(is))
		}
		out = append(out, is)
	}
	return out
}

func closeText(is TowerIssue) string {
	if is.Problem == "overlap" {
		return "standing on"
	}
	return fmt.Sprintf("only %.0f mm from", is.GapMM)
}

// towerPlace finds the free place for a tower nearest to where it is: inside
// the bed and TowerMargin (plus a little) from the parts.
func towerPlace(bed Box, t Tower, parts []Outline, x0, y0, h float64) (float64, float64, bool) {
	const step = 5.0
	need := TowerMargin + 2 + t.PartBrim
	best, bx, by := math.Inf(1), 0.0, 0.0
	for x := bed.MinX; x <= bed.MaxX; x += step {
		for y := bed.MinY; y <= bed.MaxY; y += step {
			r, b := towerGround(t, x, y, h)
			if r.MinX-b < bed.MinX+towerEdge || r.MinY-b < bed.MinY+towerEdge || r.MaxX+b > bed.MaxX-towerEdge || r.MaxY+b > bed.MaxY-towerEdge {
				continue
			}
			if partsGap(r, parts, need) < need {
				continue
			}
			if d := math.Hypot(x-x0, y-y0); d < best {
				best, bx, by = d, x, y
			}
		}
	}
	return bx, by, !math.IsInf(best, 1)
}

// partsGap is the distance between a box and the nearest of the parts (0 when
// they touch or overlap). A part whose hull is nearer than enough is measured
// by its real ground when that is known, and then no further than enough.
func partsGap(r Box, parts []Outline, enough float64) float64 {
	g := math.Inf(1)
	for _, p := range parts {
		pg := polyGap(r, p.Hull)
		if pg < enough && p.ground != nil {
			pg = math.Max(pg, p.ground.gap(r, enough)) // neither is ever more than the real gap
		}
		g = math.Min(g, pg)
	}
	return g
}

// polyGap is the distance between a box and a convex polygon (or a point or
// segment), 0 when they touch or overlap.
func polyGap(r Box, poly []Pt) float64 {
	if len(poly) == 0 {
		return math.Inf(1)
	}
	corners := []Pt{{r.MinX, r.MinY}, {r.MaxX, r.MinY}, {r.MaxX, r.MaxY}, {r.MinX, r.MaxY}}
	if inConvex(poly, Pt{(r.MinX + r.MaxX) / 2, (r.MinY + r.MaxY) / 2}) {
		return 0
	}
	g := math.Inf(1)
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		if segHitsBox(a, b, r) {
			return 0
		}
		g = math.Min(g, math.Min(boxPointGap(r, a), boxPointGap(r, b)))
		for j := range corners {
			g = math.Min(g, segPointGap(a, b, corners[j]))
		}
	}
	return g
}

func boxPointGap(r Box, p Pt) float64 {
	dx := math.Max(0, math.Max(r.MinX-p.X, p.X-r.MaxX))
	dy := math.Max(0, math.Max(r.MinY-p.Y, p.Y-r.MaxY))
	return math.Hypot(dx, dy)
}

func segPointGap(a, b, p Pt) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l))
	}
	return math.Hypot(a.X+t*dx-p.X, a.Y+t*dy-p.Y)
}

// segHitsBox tells whether segment a-b touches the box (Liang-Barsky clip).
func segHitsBox(a, b Pt, r Box) bool {
	t0, t1 := 0.0, 1.0
	dx, dy := b.X-a.X, b.Y-a.Y
	for _, e := range [4][2]float64{{-dx, a.X - r.MinX}, {dx, r.MaxX - a.X}, {-dy, a.Y - r.MinY}, {dy, r.MaxY - a.Y}} {
		p, q := e[0], e[1]
		if p == 0 {
			if q < 0 {
				return false
			}
			continue
		}
		t := q / p
		if p < 0 {
			t0 = math.Max(t0, t)
		} else {
			t1 = math.Min(t1, t)
		}
		if t0 > t1 {
			return false
		}
	}
	return true
}

// inConvex tells whether p is inside a convex polygon given counterclockwise.
func inConvex(poly []Pt, p Pt) bool {
	if len(poly) < 3 {
		return false
	}
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		if (b.X-a.X)*(p.Y-a.Y)-(b.Y-a.Y)*(p.X-a.X) < 0 {
			return false
		}
	}
	return true
}

// convexHull is the convex hull of the points, counterclockwise (Andrew's
// monotone chain).
func convexHull(pts []Pt) []Pt {
	sort.Slice(pts, func(i, j int) bool {
		if pts[i].X != pts[j].X {
			return pts[i].X < pts[j].X
		}
		return pts[i].Y < pts[j].Y
	})
	if len(pts) < 3 {
		return pts
	}
	cross := func(o, a, b Pt) float64 { return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X) }
	h := make([]Pt, 0, 2*len(pts))
	for _, p := range pts {
		for len(h) >= 2 && cross(h[len(h)-2], h[len(h)-1], p) <= 0 {
			h = h[:len(h)-1]
		}
		h = append(h, p)
	}
	for i, lo := len(pts)-2, len(h)+1; i >= 0; i-- {
		p := pts[i]
		for len(h) >= lo && cross(h[len(h)-2], h[len(h)-1], p) <= 0 {
			h = h[:len(h)-1]
		}
		h = append(h, p)
	}
	return h[:len(h)-1]
}
