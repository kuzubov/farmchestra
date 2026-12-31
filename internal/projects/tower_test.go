package projects

import (
	"math"
	"testing"
)

// chuck is a round part: its outline, box and height.
func chuck(cx, cy, r, h float64) Plate {
	var o []Pt
	for i := 0; i < 64; i++ {
		a := 2 * math.Pi * float64(i) / 64
		o = append(o, Pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	return Plate{Index: 1, Box: &Box{MinX: cx - r, MinY: cy - r, MaxX: cx + r, MaxY: cy + r, MaxZ: h}, Outlines: []Outline{{Hull: o}}}
}

func towerMeta(p Plate, x, y float64) Meta {
	return Meta{
		Bed:       &Box{MaxX: 340, MaxY: 320},
		Filaments: []Filament{{Slot: 1}, {Slot: 2}},
		Tower:     &Tower{X: []float64{x}, Y: []float64{y}, Width: 60, Brim: -1, Rib: true, PartBrim: 5},
		Plates:    []Plate{p},
	}
}

// The Pottery Chuck files of 2026-12-09 (H2S bed): the farm's slicer sliced
// A and refused E and J with the tower at 165,250; the generator's slim G
// with the tower in the corner at 274.5,266.4 sliced.
func TestTowerIssues(t *testing.T) {
	if got := TowerIssues(towerMeta(chuck(169, 159, 60, 100), 165, 250)); len(got) != 0 {
		t.Errorf("A 120mm: %+v", got)
	}
	if got := TowerIssues(towerMeta(chuck(169, 159, 120, 240), 274.5, 266.4)); len(got) != 0 {
		t.Errorf("slim G, tower in the corner: %+v", got)
	}
	e := TowerIssues(towerMeta(chuck(153, 146, 100, 180), 165, 250))
	if len(e) != 1 || e[0].Problem != "overlap" || e[0].Disable {
		t.Fatalf("E 200mm: %+v", e)
	}
	if got := TowerIssues(towerMeta(chuck(153, 146, 100, 180), e[0].FixX, e[0].FixY)); len(got) != 0 {
		t.Errorf("E with the suggested place %v,%v: %+v", e[0].FixX, e[0].FixY, got)
	}
	j := TowerIssues(towerMeta(chuck(170, 160, 150, 300), 165, 250))
	if len(j) != 1 || !j[0].Disable {
		t.Fatalf("J 300mm: %+v", j)
	}
	one := towerMeta(chuck(170, 160, 150, 300), 165, 250)
	one.Filaments = one.Filaments[:1]
	if got := TowerIssues(one); len(got) != 0 {
		t.Errorf("one filament: %+v", got)
	}
	// Without outlines the box of the parts counts.
	box := chuck(169, 159, 120, 240)
	box.Outlines = nil
	if got := TowerIssues(towerMeta(box, 274.5, 266.4)); len(got) != 1 {
		t.Errorf("box only: %+v", got)
	}
}

func TestConvexHull(t *testing.T) {
	h := convexHull([]Pt{{0, 0}, {10, 0}, {5, 5}, {10, 10}, {0, 10}, {3, 3}})
	if len(h) != 4 || !inConvex(h, Pt{5, 5}) || inConvex(h, Pt{11, 5}) {
		t.Errorf("hull %v", h)
	}
	if g := polyGap(Box{MinX: 13, MinY: 4, MaxX: 20, MaxY: 6}, h); math.Abs(g-3) > 1e-9 {
		t.Errorf("gap %v", g)
	}
}

// Bambu Studio 2.09 writes prime_tower_rib_wall and no wipe_tower_wall_type
// (the generator's MagicSchool stamps, 2026-12-20, were taken for a plain
// 60 mm tower).
func TestRibTowerKeys(t *testing.T) {
	cases := []struct {
		ribWall, wallType string
		want              bool
	}{
		{"1", "", true},
		{"0", "", false},
		{"", "rib", true},
		{"", "rectangle", false},
		{"", "", false},
		{"1", "rib", true},
		{"0", "rib", false},
	}
	for _, c := range cases {
		if got := ribTower(c.ribWall, c.wallType); got != c.want {
			t.Errorf("rib wall %q, wall type %q: %v, want %v", c.ribWall, c.wallType, got, c.want)
		}
	}
	var m Meta
	readProjectSettings(&m, []byte(`{"enable_prime_tower": "1", "prime_tower_rib_wall": "1", "prime_tower_width": "60",
		"wipe_tower_x": ["243.274"], "wipe_tower_y": ["60.776"]}`))
	if m.Tower == nil || !m.Tower.Rib {
		t.Fatalf("2.09 project: tower %+v, want a rib tower", m.Tower)
	}
}
