package projects

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestVariantOf(t *testing.T) {
	cases := map[string]string{
		"slicer/x.3mf":              "",
		"print/x.gcode.3mf":         "",
		"print/50mm/x.gcode.3mf":    "",
		"slicer/50mm/x.3mf":         "50mm",
		"slicer/50mm/deep/x.3mf":    "50mm",
		"source/50mm/x.stl":         "",
		"photos/a.jpg":              "",
		"slicer/Font A 50 mm/a.3mf": "Font A 50 mm",
	}
	for in, want := range cases {
		if got := VariantOf(in); got != want {
			t.Errorf("VariantOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVariantName(t *testing.T) {
	cases := map[string]string{
		"50mm":                             "50mm",
		"  Font  A 50 mm ":                 "Font A 50 mm",
		"\u0428\u0440\u0438\u0444\u0442 A": "Shrift A",
		"a/b":                              "b",
	}
	for in, want := range cases {
		if got, err := VariantName(in); err != nil || got != want {
			t.Errorf("VariantName(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "  ", "..", ".hidden"} {
		if _, err := VariantName(bad); err == nil {
			t.Errorf("VariantName(%q) accepted", bad)
		}
	}
	if !lessNatural("", "a") || !lessNatural("30mm", "100mm") || lessNatural("100mm", "30mm") {
		t.Error("natural order")
	}
}

func TestVariants(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	st, err := store.Open(filepath.Join(base, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	printers := []printer.Status{{ID: "h2s", ProductName: "Bambu Lab H2S"}}
	m := New(slog.New(slog.NewTextHandler(io.Discard, nil)), filepath.Join(base, "projects"), st,
		groups.Source{Printers: func() []printer.Status { return printers }, Store: st})

	cat, err := st.CreateCategory(ctx, "Cutters")
	if err != nil {
		t.Fatal(err)
	}
	name := "Cutters font A"
	p, err := m.Create(ctx, Input{Name: &name, Category: &cat.ID})
	if err != nil || p.CategoryID != cat.ID {
		t.Fatalf("create %+v %v", p, err)
	}
	bad := int64(999)
	if _, err := m.Update(ctx, p.ID, Input{Category: &bad}); err == nil {
		t.Error("unknown category accepted")
	}

	if v, err := m.CreateVariant(ctx, p, "70mm"); err != nil || v != "70mm" {
		t.Fatalf("create variant %q %v", v, err)
	}
	if _, err := m.CreateVariant(ctx, p, "70mm"); err != ErrVariantExists {
		t.Errorf("duplicate variant: %v", err)
	}
	f, err := m.UploadTo(ctx, p, "50mm", "cat_h2s.3mf", bytes.NewReader(slicedFile(t, false)), false)
	if err != nil || f.Path != "slicer/50mm/cat_h2s.3mf" || f.Variant != "50mm" {
		t.Fatalf("upload into variant %+v %v", f, err)
	}
	// Models are shared: the variant is ignored for them.
	if f, err := m.UploadTo(ctx, p, "50mm", "cat.stl", bytes.NewReader([]byte("solid")), false); err != nil || f.Path != "source/cat.stl" {
		t.Fatalf("model upload %+v %v", f, err)
	}
	// Photos of a variant go into its folder and become its picture.
	ph, err := m.UploadTo(ctx, p, "50mm", "printed.jpg", bytes.NewReader([]byte("jpeg")), false)
	if err != nil || ph.Path != "slicer/50mm/printed.jpg" || ph.Variant != "50mm" || ph.Kind != FileImage {
		t.Fatalf("photo upload %+v %v", ph, err)
	}
	files, err := m.Sync(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	vs := m.Variants(p, files)
	if vs[0].Photos != 1 || vs[0].Cover != ph.ID || vs[0].Files != 1 {
		t.Fatalf("variant photo %+v", vs[0])
	}
	if len(vs) != 2 || vs[0].Name != "50mm" || vs[1].Name != "70mm" {
		t.Fatalf("variants %+v", vs)
	}
	if vs[0].Files != 1 || len(vs[0].Models) != 1 || vs[0].Models[0].Model != "Bambu Lab H2S" ||
		len(vs[0].Models[0].Plates) != 1 || vs[0].Models[0].Plates[0].Pieces != 1 {
		t.Fatalf("variant 50mm %+v", vs[0])
	}

	if v, err := m.RenameVariant(ctx, p, "50mm", "55mm"); err != nil || v != "55mm" {
		t.Fatalf("rename %q %v", v, err)
	}
	if _, err := os.Stat(filepath.Join(m.Dir(p), "slicer", "55mm", "cat_h2s.3mf")); err != nil {
		t.Fatalf("not renamed: %v", err)
	}
	if _, err := m.RenameVariant(ctx, p, "55mm", "70mm"); err != ErrVariantExists {
		t.Errorf("rename onto existing: %v", err)
	}
	if err := m.DeleteVariant(ctx, p, "55mm"); err != nil {
		t.Fatal(err)
	}
	files, _ = m.Sync(ctx, p)
	if vs := m.Variants(p, files); len(vs) != 1 || vs[0].Name != "70mm" || len(files) != 1 { // the photo went with the variant
		t.Fatalf("after delete %+v files %d", vs, len(files))
	}
	if err := m.DeleteVariant(ctx, p, ""); err != ErrVariantNotFound {
		t.Errorf("default variant deleted: %v", err)
	}

	// Deleting the category leaves the product without one.
	if err := st.DeleteCategory(ctx, cat.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetProject(ctx, p.ID); got.CategoryID != 0 {
		t.Errorf("category kept: %d", got.CategoryID)
	}
}

// An OrcaSlicer run gives one G-code per plate: summed up as one estimate with
// every plate, the objects of each plate taken from the slicer project.
func TestReadOutputsPerPlate(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"cat_plate1.gcode", "cat_plate2.gcode"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("; printer_model = Creality K2 Plus\nG28\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, outputsFile),
		[]byte(`[{"name":"cat_plate2.gcode","plate":2},{"name":"cat_plate1.gcode","plate":1}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := store.ProjectFile{Meta: []byte(`{"printer_model":"Creality K2 Plus","plates":[{"index":1,"objects":["a","b"]},{"index":2,"objects":["c"]}]}`)}
	outs, meta, err := readOutputs(dir, f)
	if err != nil || len(outs) != 2 || outs[0].Plate != 1 {
		t.Fatalf("outputs %+v %v", outs, err)
	}
	pl := platesOf(*meta)
	if len(pl) != 2 || pl[0].Pieces != 2 || pl[1].Pieces != 1 || meta.PrinterModel != "Creality K2 Plus" {
		t.Fatalf("estimate %+v plates %+v", meta, pl)
	}
	if out, plates := outs[1], meta.GcodePlates; out.Name != "cat_plate2.gcode" || len(plates) != 2 {
		t.Fatalf("plate 2 %+v %v", out, plates)
	}
}
