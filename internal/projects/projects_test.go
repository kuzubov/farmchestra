package projects

import (
	"archive/zip"
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Keychain Cat": "keychain_cat",
		"\u0411\u0440\u0435\u043b\u043e\u043a \u043a\u043e\u0442": "brelok_kot",
		"  a--b  ":                   "a_b",
		"\u0429\u0438\u0442 #2 (v3)": "shchit_2_v3",
		"":                           "",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	if got := FolderName("", 12); got != "project_P0012" {
		t.Errorf("FolderName = %q", got)
	}
}

func TestKindOf(t *testing.T) {
	cases := map[string]string{
		"a.STL": FileModel, "b.step": FileModel, "c.3mf": FileSlicer, "d.gcode.3mf": FilePrint,
		"e.gcode": FilePrint, "f.jpg": FileImage, "g.pdf": FileOther,
	}
	for in, want := range cases {
		if got := KindOf(in); got != want {
			t.Errorf("KindOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameModel(t *testing.T) {
	if !SameModel("Bambu Lab H2D", "H2D") || !SameModel("Creality K2 Plus", "K2 Plus") {
		t.Error("loose match failed")
	}
	if SameModel("Bambu Lab H2D", "Bambu Lab H2S") || SameModel("", "x") {
		t.Error("false match")
	}
}

// slicedFile builds a minimal Bambu 3MF for an H2S with one plate, sliced or not.
func slicedFile(t *testing.T, sliced bool) []byte { return slicedFor(t, sliced, "Bambu Lab H2S") }

// slicedFor builds a minimal Bambu 3MF for a printer model.
func slicedFor(t *testing.T, sliced bool, model string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	add("3D/3dmodel.model", `<model><metadata name="Application">BambuStudio-02.08.00.00</metadata></model>`)
	add("Metadata/slice_info.config", `<config><plate>
		<metadata key="index" value="1"/><metadata key="prediction" value="3725"/><metadata key="weight" value="12.50"/>
		<object identify_id="1" name="cat.stl" skipped="false"/>
		<filament id="2" type="PLA" color="#FF0000" used_m="4.1" used_g="12.50"/>
	</plate></config>`)
	add("Metadata/project_settings.config", `{"printer_model": "`+model+`", "nozzle_diameter": ["0.4"]}`)
	if sliced {
		add("Metadata/plate_1.gcode", "; HEADER_BLOCK_START\n; printer_model = Bambu Lab H2S\n; nozzle_diameter = 0.4\n; HEADER_BLOCK_END\nG28\n")
	}
	add("Metadata/plate_1.png", "\x89PNG fake")
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProjectFlow(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	st, err := store.Open(filepath.Join(base, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	printers := []printer.Status{
		{ID: "h2s", ProductName: "Bambu Lab H2S"},
		{ID: "k2", ProductName: "Creality K2 Plus"},
	}
	m := New(slog.New(slog.NewTextHandler(os.Stderr, nil)), filepath.Join(base, "projects"), st,
		groups.Source{Printers: func() []printer.Status { return printers }, Store: st})

	name := "Cat keychain"
	tags := []string{"keychain", " Keychain ", "cats"}
	p, err := m.Create(ctx, Input{Name: &name, Tags: &tags})
	if err != nil {
		t.Fatal(err)
	}
	if p.Folder != "cat_keychain_P0001" || len(p.Tags) != 2 {
		t.Fatalf("project %+v", p)
	}

	// Print files (G-code) are not kept: the farm slices the project when it prints.
	if _, err := m.Upload(ctx, p, "cat_h2s.gcode.3mf", bytes.NewReader(slicedFile(t, true)), false); err != ErrPrintFile {
		t.Fatalf("print file accepted: %v", err)
	}
	if _, err := m.Upload(ctx, p, "cat.gcode", strings.NewReader("G28"), false); err != ErrPrintFile {
		t.Fatalf("G-code accepted: %v", err)
	}
	// A slicer project (3MF with settings, not sliced) goes to slicer/, the model to source/.
	proj := slicedFile(t, false)
	f, err := m.Upload(ctx, p, "cat.3mf", bytes.NewReader(proj), false)
	if err != nil || f.Path != "slicer/cat.3mf" || f.Kind != FileSlicer || !f.Thumb {
		t.Fatalf("slicer project %+v %v", f, err)
	}
	if !strings.Contains(string(f.Meta), `"printer_model":"Bambu Lab H2S"`) {
		t.Fatalf("meta %s", f.Meta)
	}
	if _, err := m.Upload(ctx, p, "cat.stl", strings.NewReader("solid cat"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upload(ctx, p, "cat.stl", strings.NewReader("solid cat 2"), false); err != ErrExists {
		t.Fatalf("duplicate upload: %v", err)
	}

	// A file put into the folder by hand is picked up; G-code there is ignored.
	k2 := slicedFor(t, false, "Creality K2 Plus")
	if err := os.WriteFile(filepath.Join(m.Dir(p), "slicer", "cat_k2.3mf"), k2, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(m.Dir(p), "print"), 0o755)
	if err := os.WriteFile(filepath.Join(m.Dir(p), "print", "old.gcode"), []byte("G28\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := m.Sync(ctx, p)
	if err != nil || len(files) != 3 {
		t.Fatalf("sync: %v %v", files, err)
	}
	targets, err := m.Targets(ctx, p, files)
	if err != nil || len(targets) != 2 || !targets[0].Ready || !targets[1].Ready {
		t.Fatalf("targets %+v %v", targets, err)
	}

	// Deny the K2: only the H2S remains.
	deny := []string{groups.ModelID("Creality K2 Plus")}
	newName := "Cat keychain big"
	p, err = m.Update(ctx, p.ID, Input{Name: &newName, Deny: &deny})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "projects", "cat_keychain_big_P0001", "slicer", "cat_k2.3mf")); err != nil {
		t.Fatalf("folder not renamed: %v", err)
	}
	files, _ = m.Sync(ctx, p)
	targets, _ = m.Targets(ctx, p, files)
	if len(targets) != 1 || targets[0].PrinterID != "h2s" {
		t.Fatalf("targets after deny %+v", targets)
	}

	// Removing a file by hand drops its record.
	os.Remove(filepath.Join(m.Dir(p), "source", "cat.stl"))
	if files, _ = m.Sync(ctx, p); len(files) != 2 {
		t.Fatalf("after removal %d files", len(files))
	}
	if err := m.Delete(ctx, p.ID, store.DeletedByHand); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.Dir(p)); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
}
