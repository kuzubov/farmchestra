package projects

import (
	"math"
	"testing"
)

// frameMesh is a flat frame: 200 x 280 mm outside, bars of 20 mm.
func frameMesh() *mesh {
	return &mesh{
		v: [][3]float32{{0, 0, 0}, {200, 0, 0}, {200, 280, 0}, {0, 280, 0}, {20, 20, 0}, {180, 20, 0}, {180, 260, 0}, {20, 260, 0}},
		t: [][3]int32{{0, 1, 5}, {0, 5, 4}, {1, 2, 6}, {1, 6, 5}, {2, 3, 7}, {2, 7, 6}, {3, 0, 4}, {3, 4, 7}},
	}
}

func framePlate(real bool) Plate {
	ms := frameMesh()
	o := Outline{Hull: []Pt{{70, 20}, {270, 20}, {270, 300}, {70, 300}}}
	if real {
		o.ground = meshGround(ms, parseMatrix("1 0 0 0 1 0 0 0 1 70 20 0"), 0, 0)
	}
	return Plate{Index: 1, Box: &Box{MinX: 70, MinY: 20, MaxX: 270, MaxY: 300, MaxZ: 20}, Outlines: []Outline{o}}
}

// A tower in the opening of a frame is fine (P0061 of 2026-12-31 was reported
// as an overlap); on a bar or beside it, it is not.
func TestTowerInFrame(t *testing.T) {
	if got := TowerIssues(towerMeta(framePlate(true), 155, 145)); len(got) != 0 {
		t.Errorf("tower in the opening: %+v", got)
	}
	if got := TowerIssues(towerMeta(framePlate(false), 155, 145)); len(got) != 1 {
		t.Errorf("only the hull known: %+v", got)
	}
	if got := TowerIssues(towerMeta(framePlate(true), 80, 145)); len(got) != 1 || got[0].Problem != "overlap" {
		t.Errorf("tower on a bar: %+v", got)
	}
	// 6 mm from the bar, 5 of them the brim of the part.
	got := TowerIssues(towerMeta(framePlate(true), 96, 145))
	if len(got) != 1 || got[0].Problem != "too_close" || got[0].GapMM > 1 || got[0].GapMM < 0.4 {
		t.Fatalf("tower beside a bar: %+v", got)
	}
	if again := TowerIssues(towerMeta(framePlate(true), got[0].FixX, got[0].FixY)); got[0].Disable || len(again) != 0 {
		t.Errorf("suggested place %+v: %+v", got[0], again)
	}
}

func TestGroundGap(t *testing.T) {
	g := meshGround(frameMesh(), parseMatrix("1 0 0 0 1 0 0 0 1 0 0 0"), 0, 0)
	cases := []struct {
		r    Box
		want float64
	}{
		{Box{MinX: 90, MinY: 130, MaxX: 110, MaxY: 150}, 50}, // enough
		{Box{MinX: 30, MinY: 130, MaxX: 50, MaxY: 150}, 10},
		{Box{MinX: 210, MinY: 130, MaxX: 230, MaxY: 150}, 10},
		{Box{MinX: 5, MinY: 130, MaxX: 8, MaxY: 133}, 0}, // all inside a bar
		{Box{MinX: -50, MinY: -50, MaxX: 300, MaxY: 300}, 0},
	}
	for _, c := range cases {
		// Never more than the real gap, at most one cell less.
		if got := g.gap(c.r, 50); got > c.want+1e-9 || got < c.want-groundCell*math.Sqrt2 {
			t.Errorf("gap %+v: %v, want %v", c.r, got, c.want)
		}
	}
}
