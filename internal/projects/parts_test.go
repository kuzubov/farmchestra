package projects

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPartLabel(t *testing.T) {
	for in, want := range map[string]string{"glyph_0058": "X", "glyph_006D": "m", "uni0416": "\u0416", "Cube.stl": "Cube", "glyph_0020": "glyph_0020",
		"glyph_0041 + glyph_0042": "A + B", "Letter Q": "Letter Q", "glyphs": "glyphs"} {
		if got := PartLabel(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// boxMesh is a closed box.
func boxMesh(x0, y0, x1, y1, h int) string {
	var b strings.Builder
	b.WriteString("<mesh><vertices>")
	for _, z := range []int{0, h} {
		for _, p := range [][2]int{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
			fmt.Fprintf(&b, `<vertex x="%d" y="%d" z="%d"/>`, p[0], p[1], z)
		}
	}
	b.WriteString("</vertices><triangles>")
	for _, t := range [][3]int{{0, 2, 1}, {0, 3, 2}, {4, 5, 6}, {4, 6, 7}, {0, 1, 5}, {0, 5, 4}, {1, 2, 6}, {1, 6, 5}, {2, 3, 7}, {2, 7, 6}, {3, 0, 4}, {3, 4, 7}} {
		fmt.Fprintf(&b, `<triangle v1="%d" v2="%d" v3="%d"/>`, t[0], t[1], t[2])
	}
	b.WriteString("</triangles></mesh>")
	return b.String()
}

// partsProject: plate 1 has a set of two letters with a dot on one of them (one
// object, a modifier over all) and a stand placed twice; plate 2 a letter X.
func partsProject(t *testing.T) string {
	mesh := func(id int, body string) string {
		return fmt.Sprintf("<object id=\"%d\" type=\"model\">%s</object>\n", id, body)
	}
	comp := func(ids ...int) string {
		s := "<components>\n"
		for _, id := range ids {
			s += fmt.Sprintf("<component objectid=\"%d\" transform=\"1 0 0 0 1 0 0 0 1 0 0 0\"/>\n", id)
		}
		return s + "</components>"
	}
	model := `<model><resources>` + "\n" +
		mesh(1, boxMesh(0, 0, 20, 20, 10)) + mesh(2, boxMesh(40, 0, 60, 60, 10)) + mesh(3, boxMesh(5, 5, 10, 10, 20)) + mesh(4, boxMesh(-5, -5, 70, 70, 2)) +
		mesh(5, comp(1, 2, 3, 4)) + mesh(6, boxMesh(0, 0, 10, 10, 10)) + mesh(7, comp(6)) + mesh(8, boxMesh(0, 0, 10, 10, 10)) +
		`</resources><build>
<item objectid="5" transform="1 0 0 0 1 0 0 0 1 100 100 0" printable="1"/>
<item objectid="7" transform="1 0 0 0 1 0 0 0 1 20 20 0" printable="1"/>
<item objectid="7" transform="1 0 0 0 1 0 0 0 1 50 20 0" printable="1"/>
<item objectid="8" transform="1 0 0 0 1 0 0 0 1 340 20 0" printable="1"/>
</build></model>`
	part := func(id int, kind, name string) string {
		return fmt.Sprintf("<part id=\"%d\" subtype=\"%s\">\n<metadata key=\"name\" value=\"%s\"/>\n</part>\n", id, kind, name)
	}
	inst := func(obj, n int) string {
		return fmt.Sprintf("<model_instance>\n<metadata key=\"object_id\" value=\"%d\"/>\n<metadata key=\"instance_id\" value=\"%d\"/>\n</model_instance>\n", obj, n)
	}
	settings := `<config>
<object id="5">
<metadata key="name" value="cutter_01"/>
` + part(1, "normal_part", "glyph_0054") + part(2, "normal_part", "glyph_0058") + part(3, "normal_part", "dot") + part(4, "modifier_part", "bottom_band") + `</object>
<object id="7">
<metadata key="name" value="Stand"/>
` + part(6, "normal_part", "Stand") + `</object>
<object id="8">
<metadata key="name" value="glyph_0058"/>
</object>
<plate>
<metadata key="plater_id" value="1"/>
` + inst(5, 0) + inst(7, 0) + inst(7, 1) + `</plate>
<plate>
<metadata key="plater_id" value="2"/>
` + inst(8, 0) + `</plate>
</config>`
	return writeZip(t, map[string]string{mainModel: model, platesFile: settings,
		settingsFile: `{"printable_area": ["0x0", "250x0", "250x250", "0x250"], "printer_model": "Test", "printable_height": "250"}`})
}

func keysOf(pp *PlateParts) []string {
	var l []string
	for _, p := range pp.Parts {
		l = append(l, p.Key)
	}
	return l
}

func TestPlateParts(t *testing.T) {
	in := partsProject(t)
	pp, err := ReadPlateParts(in, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The dot stands on the T: they go together. The X stands apart.
	want := []string{"glyph_0054 + dot", "glyph_0058", "Stand", "Stand#2"}
	if got := keysOf(pp); !slices.Equal(got, want) {
		t.Fatalf("things %q, want %q", got, want)
	}
	if l := pp.Parts[3].Label; l != "Stand (2)" {
		t.Errorf("label %q", l)
	}
	// 4000 + 500, 12000, 1000, 1000 mm3.
	if s := pp.Parts[1].Share; s < 0.64 || s > 0.66 {
		t.Errorf("share of X %v", s)
	}
	if r := pp.Parts[2].Rows; len(r) == 0 || r[0] < 19 || r[0] > 20 || r[1] < 19 || r[1] > 20 {
		t.Errorf("shape of the stand %v", r)
	}
	labels, err := PlateLabels(in)
	if err != nil || !slices.Equal(labels[1], []string{"T", "X", "dot", "Stand", "Stand"}) || !slices.Equal(labels[2], []string{"X"}) {
		t.Errorf("labels %v %v", labels, err)
	}
}

func TestKeepParts(t *testing.T) {
	in := partsProject(t)
	keep := func(keys ...string) (*PlateParts, projectParts) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "out.3mf")
		if err := keepParts(in, out, 1, keys); err != nil {
			t.Fatal(err)
		}
		pp, err := ReadPlateParts(out, 1)
		if err != nil {
			t.Fatal(err)
		}
		parts, err := readParts(out)
		if err != nil {
			t.Fatal(err)
		}
		if other, err := ReadPlateParts(out, 2); err != nil || len(other.Parts) != 1 {
			t.Errorf("plate 2 changed: %+v %v", other, err)
		}
		return pp, parts
	}
	full, _ := ReadPlateParts(in, 1)
	pp, parts := keep("glyph_0058")
	// One thing is left of the object, so it goes by the object's name; it has not moved.
	if len(pp.Parts) != 1 || !slices.Equal(pp.Parts[0].Rows, full.Parts[1].Rows) {
		t.Fatalf("only X: %+v", pp.Parts)
	}
	if s := string(parts.plates); strings.Contains(s, "glyph_0054") || strings.Contains(s, `"dot"`) || !strings.Contains(s, "bottom_band") {
		t.Errorf("settings: %s", s)
	}
	if s := string(parts.model); strings.Count(s, `printable="0"`) != 2 || strings.Count(s, "<component ") != 3 {
		t.Errorf("model: %s", s)
	}
	// An object none of whose parts is wanted stays as it is, not printed.
	if pp, parts = keep("Stand#2"); !slices.Equal(pp.Parts[0].Rows, full.Parts[3].Rows) || len(pp.Parts) != 1 {
		t.Errorf("one stand: %+v", pp.Parts)
	}
	if s := string(parts.plates); !strings.Contains(s, "glyph_0054") {
		t.Errorf("the set was cut: %s", s)
	}
	for _, keys := range [][]string{{"glyph_0059"}, nil} {
		if err := keepParts(in, filepath.Join(t.TempDir(), "x.3mf"), 1, keys); !errors.Is(err, ErrNoParts) {
			t.Errorf("%v: %v", keys, err)
		}
	}
}
