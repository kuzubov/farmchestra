package projects

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cube is a closed cube of 12 triangles.
func cube() *mesh {
	m := &mesh{}
	for i := 0; i < 8; i++ {
		m.v = append(m.v, [3]float32{float32(i & 1), float32(i >> 1 & 1), float32(i >> 2)})
	}
	for _, q := range [][4]int32{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}} {
		m.t = append(m.t, [3]int32{q[0], q[1], q[2]}, [3]int32{q[0], q[2], q[3]})
	}
	return m
}

func TestCheckMesh(t *testing.T) {
	if is := checkMesh(cube()); is != nil {
		t.Fatalf("closed cube: %+v", is)
	}
	// Two holes: one triangle, and a whole side.
	m := cube()
	m.t = append([][3]int32{}, m.t[1:10]...)
	is := checkMesh(m)
	if is == nil || !is.CanFix || is.Holes == 0 || is.Open == 0 {
		t.Fatalf("holes: %+v", is)
	}
	m.t = append(m.t, is.fill...)
	if left := checkMesh(m); left != nil {
		t.Fatalf("not closed: %+v", left)
	}
	if len(m.t) != 12 {
		t.Errorf("%d triangles, want 12", len(m.t))
	}
	// A triangle facing the wrong way cannot be fixed by closing holes.
	m = cube()
	m.t[0][0], m.t[0][1] = m.t[0][1], m.t[0][0]
	if is := checkMesh(m); is == nil || is.CanFix || is.Turned != 3 {
		t.Errorf("turned: %+v", is)
	}
	// Vertices written once per triangle are the same places.
	src, m := cube(), &mesh{}
	for _, tr := range src.t {
		n := int32(len(m.v))
		m.v = append(m.v, src.v[tr[0]], src.v[tr[1]], src.v[tr[2]])
		m.t = append(m.t, [3]int32{n, n + 1, n + 2})
	}
	if is := checkMesh(m); is != nil {
		t.Errorf("loose triangles: %+v", is)
	}
}

func TestCloseHoles(t *testing.T) {
	in := `<model><resources><object id="1" type="model"><mesh><vertices><vertex x="0" y="0" z="0"/></vertices>` +
		`<triangles><triangle v1="0" v2="1" v3="2" paint_color="8"/></triangles></mesh></object>` +
		`<object id="2"><mesh><triangles></triangles></mesh></object></resources></model>`
	var out bytes.Buffer
	if err := closeHoles(strings.NewReader(in), &out, map[string][][3]int32{"1": {{2, 1, 0}}}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(in, `paint_color="8"/>`, `paint_color="8"/><triangle v1="2" v2="1" v3="0"/>`+"\n", 1)
	if out.String() != want {
		t.Errorf("got %s", out.String())
	}
}

// TestMeshLocalFiles checks real projects: FARM_MESH_GLOB=D:/x/*/*.3mf
func TestMeshLocalFiles(t *testing.T) {
	pattern := os.Getenv("FARM_MESH_GLOB")
	if pattern == "" {
		t.Skip("FARM_MESH_GLOB not set")
	}
	for _, p := range strings.Split(pattern, ";") {
		files, _ := filepath.Glob(p)
		for _, f := range files {
			t.Run(filepath.Base(f), func(t *testing.T) {
				t.Parallel()
				start := time.Now()
				list, err := CheckMeshes(f)
				s := fmt.Sprintf("%s (%s)", f, time.Since(start).Round(time.Millisecond))
				if err != nil {
					t.Logf("%s: %v", s, err)
				}
				for _, is := range list {
					t.Logf("%s: %s: open %d turned %d holes %d fix %v (+%d)", s, is.Name, is.Open, is.Turned, is.Holes, is.CanFix, len(is.fill))
				}
				if len(list) == 0 && time.Since(start) > 3*time.Second {
					t.Logf("%s: ok", s)
				}
			})
		}
	}
}
