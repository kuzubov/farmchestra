package projects

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// gcodeLayers writes a Bambu style G-code: per layer the filament changes
// (M620 S<n>A, 0-based) with the extrusion each gets, plus a prime tower and a
// brim on the first layer that do not count.
func gcodeLayers(layers [][2][]float64) string {
	var b strings.Builder
	b.WriteString("M83\n")
	for i, l := range layers {
		b.WriteString("; CHANGE_LAYER\n; Z_HEIGHT: " + ftoa(0.2*float64(i+1)) + "\n")
		if i == 0 {
			b.WriteString("; FEATURE: Brim\nG1 X1 Y1 E50\n")
		}
		for fil, e := range l[0] {
			if e == 0 {
				continue
			}
			b.WriteString("M620 S" + itoa(fil) + "A\nT" + itoa(fil) + "\n")
			b.WriteString("; WIPE_TOWER_START\n; FEATURE: Prime tower\nG1 X5 Y5 E20\n; WIPE_TOWER_END\n")
			b.WriteString("; FEATURE: Outer wall\nG1 X2 Y2 E" + ftoa(e) + "\nG1 X3 Y3 E-0.8\n")
		}
	}
	return b.String()
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

func itoa(n int) string { return strconv.Itoa(n) }

func TestColourCheckFindsLostLayer(t *testing.T) {
	// Filament 1 everywhere; filament 2 only on the two top layers.
	want := [][2][]float64{{{100, 0}}, {{100, 0}}, {{0, 100}}, {{0, 100}}}
	// Bambu Studio's mistake: the layer below the top printed with filament 1.
	got := [][2][]float64{{{100, 0}}, {{100, 0}}, {{100, 0.4}}, {{0, 100}}}
	w := map[int]layerColours{1: readLayerColours(strings.NewReader(gcodeLayers(want)))}
	g := map[int]layerColours{1: readLayerColours(strings.NewReader(gcodeLayers(got)))}
	if w[1][20][1] != 100 || len(w[1][20]) != 1 {
		t.Fatalf("brim or tower counted: %v", w[1])
	}
	diff, ok := compareColours(g, w)
	if !ok || diff != "layer 0.6 mm misses filament 2, gets filament 1" {
		t.Fatalf("diff %q ok %v", diff, ok)
	}
	if diff, ok := compareColours(w, w); !ok || diff != "" {
		t.Fatalf("same slicing differs: %q %v", diff, ok)
	}
	// Other amounts of the same filaments (another infill, a brim) are alike.
	other := [][2][]float64{{{60, 0}}, {{140, 0}}, {{0, 90}}, {{0, 120}}}
	o := map[int]layerColours{1: readLayerColours(strings.NewReader(gcodeLayers(other)))}
	if diff, ok := compareColours(o, w); !ok || diff != "" {
		t.Fatalf("other amounts differ: %q %v", diff, ok)
	}
	// Other layer heights cannot be compared.
	o = map[int]layerColours{1: {7: {1: 10}, 33: {1: 10}}}
	if _, ok := compareColours(o, w); ok {
		t.Fatal("other layers compared")
	}
}

func TestColourCheckKlipperGcode(t *testing.T) {
	g := ";Z:0.2\n;TYPE:Skirt\nG1 X1 E30\n;TYPE:Outer wall\nT0\nG1 X1 E5\nT1\nG1 X2 E7\n;Z:0.4\nT1001\nG1 X2 E4\n"
	c := readLayerColours(strings.NewReader(g))
	if c[20][1] != 5 || c[20][2] != 7 || c[40][2] != 4 {
		t.Fatalf("%v", c)
	}
}

// The background slicing was right, but the print uses the nozzles in another
// way: its own file decides whether OrcaSlicer is asked again.
func TestLikeBackground(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, layers [][2][]float64) []Output {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(gcodeLayers(layers)), 0o644); err != nil {
			t.Fatal(err)
		}
		return []Output{{Name: name, Plate: 1, Path: path}}
	}
	right := [][2][]float64{{{100, 0}}, {{100, 0}}, {{0, 100}}, {{0, 100}}}
	lost := [][2][]float64{{{100, 0}}, {{100, 0}}, {{100, 0}}, {{0, 100}}}
	f := store.ProjectFile{ID: 7, ModTime: time.Now()}
	m := &Manager{slicing: &slicing{state: map[sliceKey]*SliceState{
		{file: 7}: {State: "done", source: f.ModTime, outputs: write("background.gcode", right)},
	}}}
	if !m.likeBackground(f, "", write("same.gcode", right)) {
		t.Error("the same filaments are not alike")
	}
	if m.likeBackground(f, "", write("lost.gcode", lost)) {
		t.Error("a lost layer was not seen")
	}
	if m.likeBackground(f, "Bambu Lab H2S", write("other.gcode", right)) {
		t.Error("no background slicing for that model, nothing to trust")
	}
	f.ModTime = f.ModTime.Add(time.Minute)
	if m.likeBackground(f, "", write("newer.gcode", right)) {
		t.Error("the background slicing of an older project was trusted")
	}
}
