package preview

import (
	"archive/zip"
	"bytes"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A cube of 10 mm drawn with two tools: the bottom half T0, the top half T1.
func cubeGcode(header bool) string {
	var b strings.Builder
	if header {
		b.WriteString("; HEADER_BLOCK_START\n; total layer number: 2\n; HEADER_BLOCK_END\n")
	}
	b.WriteString("G28\nM83\nG1 X0 Y0 E5 ; purge before the first layer\n")
	for i, z := range []float64{0.2, 5, 10} {
		b.WriteString(";LAYER_CHANGE\n")
		if i == 2 {
			b.WriteString("T1\n")
		}
		b.WriteString(";TYPE:Outer wall\n")
		b.WriteString("G1 Z" + ftoa(z) + "\nG1 X100 Y100\n")
		b.WriteString("G1 X110 Y100 E1\nG1 X110 Y110 E1\nG1 X100 Y110 E1\nG1 X100 Y100 E1\n")
		b.WriteString(";TYPE:Prime tower\nG1 X200 Y200 E1\n")
	}
	b.WriteString("T65535\nG1 X0 Y0 E-1\n")
	return b.String()
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func TestParse(t *testing.T) {
	segs, err := Parse(strings.NewReader(cubeGcode(true)))
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 12 {
		t.Fatalf("segments %d, want 12 (no purge, no tower)", len(segs))
	}
	if segs[0].Tool != 0 || segs[11].Tool != 1 || !segs[0].Wall {
		t.Fatalf("tools/walls wrong: %+v %+v", segs[0], segs[11])
	}
}

func TestBambuM620(t *testing.T) {
	g := "; CHANGE_LAYER\n; FEATURE: Sparse infill\nM620 S2A\nT2\nM621 S2A\nG1 X1 Y1\nG1 X5 Y1 E1\nM620 S65535\nT65535\n"
	segs, _ := Parse(strings.NewReader(g))
	if len(segs) != 1 || segs[0].Tool != 2 || segs[0].Wall {
		t.Fatalf("got %+v", segs)
	}
}

func TestArc(t *testing.T) {
	// A half circle of radius 10 around (10, 0), counter-clockwise from (20, 0)
	// to (0, 0) over the top: no point may leave the circle.
	g := ";LAYER_CHANGE\nG1 X20 Y0\nG3 X0 Y0 I-10 J0 E2\n"
	segs, _ := Parse(strings.NewReader(g))
	if len(segs) < 8 {
		t.Fatalf("arc in %d pieces", len(segs))
	}
	top := 0.0
	for _, s := range segs {
		if d := math.Hypot(s.X1-10, s.Y1); math.Abs(d-10) > 1e-6 {
			t.Fatalf("point off the circle: %+v", s)
		}
		top = math.Max(top, s.Y1)
	}
	if top < 9.9 {
		t.Fatalf("G3 went the wrong way round, top %.2f", top)
	}
	segs, _ = Parse(strings.NewReader(strings.Replace(g, "G3", "G2", 1)))
	for _, s := range segs {
		if s.Y1 > 1e-6 {
			t.Fatalf("G2 went over the top: %+v", s)
		}
	}
}

var red, green = color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}

func TestRenderColours(t *testing.T) {
	segs, _ := Parse(strings.NewReader(cubeGcode(false)))
	img := Render(segs, []color.RGBA{red}, 100)
	var reds, greys int
	for i := 0; i < len(img.Pix); i += 4 {
		r, g, b, a := img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
		if a == 255 && r > 100 && g == 0 && b == 0 {
			reds++
		}
		if a == 255 && r > 50 && r == g && g == b {
			greys++ // filament 2 has no colour given
		}
	}
	if reds == 0 || greys == 0 {
		t.Fatalf("reds %d greys %d", reds, greys)
	}
}

func TestIntoGCode(t *testing.T) {
	dir := t.TempDir()
	for _, header := range []bool{true, false} {
		src, dst := filepath.Join(dir, "a.gcode"), filepath.Join(dir, "b.gcode")
		os.WriteFile(src, []byte(cubeGcode(header)), 0o644)
		if err := IntoGCode(dst, src, []color.RGBA{red, green}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(dst)
		s := string(b)
		if !strings.Contains(s, "; thumbnail begin 300x300 ") || !strings.Contains(s, "; thumbnail begin 96x96 ") {
			t.Fatal("no thumbnails")
		}
		if !strings.HasSuffix(s, cubeGcode(header)[strings.Index(cubeGcode(header), "G28"):]) {
			t.Fatal("G-code changed")
		}
		if header && !strings.HasPrefix(s, "; HEADER_BLOCK_START\n; total layer number: 2\n; HEADER_BLOCK_END\n;\n; THUMBNAIL_BLOCK_START\n") {
			t.Fatalf("thumbnails not after the header: %.200s", s)
		}
		if !header && !strings.HasPrefix(s, ";\n; THUMBNAIL_BLOCK_START\n") {
			t.Fatalf("thumbnails not at the top: %.100s", s)
		}
	}
}

func TestInto3MF(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.gcode.3mf"), filepath.Join(dir, "b.gcode.3mf")
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, data := range map[string]string{"Metadata/plate_2.gcode": cubeGcode(true), "Metadata/plate_2.png": "old",
		"Metadata/plate_2_small.png": "old", "Metadata/pick_2.png": "pick", "3D/3dmodel.model": "<model/>",
		"Auxiliaries/.thumbnails/thumbnail_3mf.png": "photo", "Auxiliaries/Model Pictures/a.webp": "photo",
		"_rels/.rels": `<R Target="/3D/3dmodel.model"/><R Target="/Auxiliaries/.thumbnails/thumbnail_3mf.png" Id="rel-2"/>`} {
		w, _ := zw.Create(name)
		w.Write([]byte(data))
	}
	zw.Close()
	os.WriteFile(src, b.Bytes(), 0o644)
	if err := Into3MF(dst, src, 2, []color.RGBA{red, green}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	got := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		var d bytes.Buffer
		d.ReadFrom(rc)
		rc.Close()
		got[f.Name] = d.Bytes()
		if strings.HasSuffix(f.Name, "plate_2_small.png") && (f.Method != zip.Store || f.Flags&0x8 != 0) {
			t.Fatalf("picture written with method %d flags %x", f.Method, f.Flags)
		}
	}
	if r := string(got["_rels/.rels"]); r != `<R Target="/3D/3dmodel.model"/><R Target="/Metadata/plate_2.png" Id="rel-2"/>` {
		t.Fatalf("cover: %s", r)
	}
	// All but the two photos of the model.
	if len(got) != 6 || string(got["Metadata/pick_2.png"]) != "pick" || string(got["Metadata/plate_2.gcode"]) != cubeGcode(true) {
		t.Fatalf("other entries changed: %d", len(got))
	}
	for _, n := range []string{"Metadata/plate_2.png", "Metadata/plate_2_small.png"} {
		img, err := png.Decode(bytes.NewReader(got[n]))
		if err != nil || img.Bounds().Dx() != bambuSize {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if err := Into3MF(dst, src, 3, nil); err == nil {
		t.Fatal("a missing plate must fail")
	}
}

func TestParseColor(t *testing.T) {
	if c, ok := ParseColor("#FF8000"); !ok || c != (color.RGBA{255, 128, 0, 255}) {
		t.Fatal(c)
	}
	if c, ok := ParseColor("00FF00FF"); !ok || c != green {
		t.Fatal(c)
	}
	if _, ok := ParseColor("red"); ok {
		t.Fatal("red parsed")
	}
}

// Every colour keeps relief: walls darker than tops, black lifted off pure
// black, the hue of saturated colours kept, and no jumps between wall angles.
func TestShadeKeepsRelief(t *testing.T) {
	for _, c := range []color.RGBA{{0, 0, 0, 255}, {255, 255, 255, 255}, {255, 0, 0, 255}, {0, 0, 255, 255},
		{10, 41, 137, 255}, {244, 238, 42, 255}} {
		top := lightness(shade(c, 1))
		prev := -1.0
		for f := 0.62; f <= 0.9001; f += 0.01 {
			l := lightness(shade(c, f))
			if l >= top-0.05 {
				t.Errorf("%v: wall %.2f lightness %.3f not darker than top %.3f", c, f, l, top)
			}
			if prev >= 0 && (l < prev-0.001 || l > prev+0.02) {
				t.Errorf("%v: wall lightness jumps %.3f -> %.3f at %.2f", c, prev, l, f)
			}
			prev = l
		}
	}
	if l := lightness(shade(color.RGBA{0, 0, 0, 255}, 1)); l < 0.3 {
		t.Errorf("black top too dark: %.3f", l)
	}
	if r := shade(color.RGBA{255, 0, 0, 255}, 0.7); r.G != r.B || r.R <= r.G {
		t.Errorf("red wall lost its hue: %v", r)
	}
}
