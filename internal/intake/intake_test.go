package intake

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/queue"
	"github.com/kuzubov/farmchestra/internal/store"
)

// slicerProject builds a minimal Bambu Studio 3MF for a printer model.
func slicerProject(t *testing.T, model string, plates int, sliced bool) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	add("3D/3dmodel.model", `<model><metadata name="Application">BambuStudio-02.08.00.00</metadata><resources><object id="1"/></resources></model>`)
	cfg := `<config>`
	for i := 1; i <= plates; i++ {
		cfg += `<plate><metadata key="index" value="` + string(rune('0'+i)) + `"/>` +
			`<object identify_id="1" name="part.stl" skipped="false"/></plate>`
	}
	add("Metadata/slice_info.config", cfg+`</config>`)
	add("Metadata/project_settings.config", `{"printer_model": "`+model+`", "nozzle_diameter": ["0.4"]}`)
	if sliced {
		add("Metadata/plate_1.gcode", "; HEADER_BLOCK_START\n; printer_model = "+model+"\n; HEADER_BLOCK_END\nG28\n")
	}
	add("Metadata/plate_1.png", "\x89PNG fake")
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type env struct {
	t   *testing.T
	ctx context.Context
	st  *store.Store
	pm  *projects.Manager
	svc *Service
	dir string
}

func newEnv(t *testing.T) *env {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := t.TempDir()
	st, err := store.Open(filepath.Join(base, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	printers := []printer.Status{{ID: "h2s", ProductName: "Bambu Lab H2S"}, {ID: "h2d", ProductName: "Bambu Lab H2D"}}
	pm := projects.New(log, filepath.Join(base, "projects"), st,
		groups.Source{Printers: func() []printer.Status { return printers }, Store: st})
	q := queue.New(log, st, pm, nil, hub.New(log, st))
	return &env{t: t, ctx: context.Background(), st: st, pm: pm, svc: New(log, st, pm, q), dir: base}
}

func (e *env) file(name string, data []byte) Upload {
	p := filepath.Join(e.t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		e.t.Fatal(err)
	}
	return Upload{Name: name, Path: p}
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestReceive(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	h2s := e.file("monolith_220_h2s.3mf", slicerProject(t, "Bambu Lab H2S", 2, false))

	// A new product: category and product are created, the variant too.
	res, err := e.svc.Receive(ctx, Meta{Source: "test", Category: "Slump Mold", Product: "Monolith", Variant: "220x25mm",
		Params: []byte(`{"size":220}`)}, []Upload{h2s}, &Upload{Name: "shot.PNG", Path: e.file("shot.PNG", []byte("png")).Path})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Project.Created || res.Category == nil || !res.Category.Created || !res.Variant.Created ||
		len(res.Files) != 1 || res.Files[0].Path != "slicer/220x25mm/monolith_220_h2s.3mf" || res.Files[0].Plates != 2 ||
		res.Files[0].Model != "Bambu Lab H2S" || res.Task != nil {
		t.Fatalf("first send %+v", res)
	}
	p, _ := e.st.GetProject(ctx, res.Project.ID)
	files, _ := e.pm.Sync(ctx, p)
	vs := e.pm.Variants(p, files)
	if len(vs) != 1 || vs[0].Params == nil || vs[0].Cover == 0 || vs[0].Photos != 0 {
		t.Fatalf("variant %+v", vs)
	}
	if _, err := os.Stat(filepath.Join(e.pm.Dir(p), "slicer", "220x25mm", "render.png")); err != nil {
		t.Errorf("preview: %v", err)
	}

	// The variant has its project: another one is refused, nothing changes.
	again := e.file("monolith_220_h2s_v2.3mf", slicerProject(t, "Bambu Lab H2S", 2, false))
	_, err = e.svc.Receive(ctx, Meta{Category: "slump mold", Product: "monolith", Variant: "220x25mm"}, []Upload{again}, nil)
	if code(err) != CodeExists {
		t.Fatalf("second project: %v", err)
	}
	// With replace the new file takes the place of the old one.
	res, err = e.svc.Receive(ctx, Meta{Product: "MONO-lith", Variant: "220x25mm", Replace: true}, []Upload{again}, nil)
	if err != nil || res.Project.Created || !res.Files[0].Replaced {
		t.Fatalf("replace %+v %v", res, err)
	}
	slicerFiles := func() []projects.File {
		files, _ := e.pm.Sync(ctx, p)
		var out []projects.File
		for _, f := range files {
			if f.Kind == projects.FileSlicer {
				out = append(out, f)
			}
		}
		return out
	}
	if n := len(slicerFiles()); n != 1 {
		t.Errorf("slicer projects after replace: %d", n)
	}

	// A project for another printer model is refused too, and replaces the
	// old one with replace; the farm has no presets, so it cannot be switched
	// to the H2S (a warning says so).
	h2d := e.file("monolith_220_h2d.3mf", slicerProject(t, "Bambu Lab H2D", 3, false))
	if _, err = e.svc.Receive(ctx, Meta{Product: "Monolith", Variant: "220x25mm"}, []Upload{h2d}, nil); code(err) != CodeExists {
		t.Fatalf("other model without replace: %v", err)
	}
	res, err = e.svc.Receive(ctx, Meta{Category: "SLUMP mold", Product: "Monolith", Variant: "220x25mm", Replace: true,
		Queue: &QueueRequest{Sets: 2, Colors: "manual"}}, []Upload{h2d}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Task == nil || res.Task.Sets != 2 || len(res.Warnings) != 1 || res.Category == nil || res.Category.Name != "Slump Mold" {
		t.Fatalf("other model %+v", res)
	}
	if len(res.Printers) != 2 || res.Printers[0].How != "own" || res.Printers[0].Model != "Bambu Lab H2D" ||
		res.Printers[1].How != "no" || res.Printers[1].Problem != "no_presets" {
		t.Fatalf("printers %+v", res.Printers)
	}
	if sf := slicerFiles(); len(sf) != 1 || sf[0].Name != "monolith_220_h2d.3mf" {
		t.Fatalf("after replacing with another model: %+v", sf)
	}
	task, err := e.st.GetTask(ctx, res.Task.ID)
	if err != nil || task.Colors != "manual" || task.Variant != "220x25mm" || len(task.Plates) != 3 {
		t.Fatalf("task %+v %v", task, err)
	}
	if cats, _ := e.st.ListCategories(ctx); len(cats) != 1 {
		t.Errorf("categories %+v: an existing product keeps its category", cats)
	}
	// Locked to its own model: no warning, the other model says why.
	lock := true
	res, err = e.svc.Receive(ctx, Meta{Product: "Monolith", Variant: "220x25mm", Replace: true, LockModel: &lock}, []Upload{h2d}, nil)
	if err != nil || !res.Variant.LockModel || len(res.Warnings) != 0 || res.Printers[1].Problem != "locked" {
		t.Fatalf("locked %+v %v", res, err)
	}

	// Bad files are refused before anything is created.
	for _, bad := range []Upload{
		e.file("x.gcode", []byte("G28")),
		e.file("sliced.3mf", slicerProject(t, "Bambu Lab H2S", 1, true)),
		e.file("noprinter.3mf", slicerProject(t, "", 1, false)),
	} {
		if _, err := e.svc.Receive(ctx, Meta{Product: "Flower", Category: "New"}, []Upload{bad}, nil); code(err) != CodeBadFile {
			t.Errorf("%s: %v", bad.Name, err)
		}
	}
	two := []Upload{e.file("a.3mf", slicerProject(t, "Bambu Lab H2S", 1, false)), e.file("b.3mf", slicerProject(t, "H2S", 1, false))}
	if _, err := e.svc.Receive(ctx, Meta{Product: "Flower"}, two, nil); code(err) != CodeBadRequest {
		t.Errorf("two files: %v", err)
	}
	if list, _ := e.st.ListProjects(ctx); len(list) != 1 {
		t.Errorf("projects after refusals: %d", len(list))
	}
}

func TestSameNameOtherCategory(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	f := e.file("winter.3mf", slicerProject(t, "Bambu Lab H2S", 1, false))
	cutter, err := e.svc.Receive(ctx, Meta{Category: "Cutter", Product: "Winter", Variant: "180mm"}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The same design as a stamp: another product, not a variant of the cutter.
	stamp, err := e.svc.Receive(ctx, Meta{Category: "Stamp", Product: "Winter", Variant: "15mm"}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !stamp.Project.Created || stamp.Project.ID == cutter.Project.ID {
		t.Fatalf("stamp %+v, cutter %+v: one product", stamp.Project, cutter.Project)
	}
	// Each category finds its own product again; no category finds the first one.
	again, err := e.svc.Receive(ctx, Meta{Category: "stamp", Product: "winter", Variant: "20mm"}, []Upload{f}, nil)
	if err != nil || again.Project.Created || again.Project.ID != stamp.Project.ID {
		t.Fatalf("stamp again %+v %v", again, err)
	}
	any, err := e.svc.Receive(ctx, Meta{Product: "Winter", Variant: "200mm"}, []Upload{f}, nil)
	if err != nil || any.Project.Created || any.Project.ID != cutter.Project.ID {
		t.Fatalf("no category %+v %v", any, err)
	}
}

func TestOneOff(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	f := e.file("order.3mf", slicerProject(t, "Bambu Lab H2S", 1, false))
	// A one-off and a catalog product of the same name are different products.
	cat, err := e.svc.Receive(ctx, Meta{Product: "Order 17"}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	one, err := e.svc.Receive(ctx, Meta{Product: "Order 17", OneOff: true, Queue: &QueueRequest{}}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if one.Project.ID == cat.Project.ID || !one.Project.OneOff || one.Task == nil || one.Task.Sets != 1 {
		t.Fatalf("one-off %+v", one)
	}
	// Not deleted while its task is open, then after the keep days.
	now := time.Now()
	deleteAt := func(id int64) time.Time {
		p, err := e.st.GetProject(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return e.svc.DeleteAt(ctx, *p)
	}
	if at := deleteAt(one.Project.ID); !at.IsZero() {
		t.Fatalf("a day to delete it with an open task: %v", at)
	}
	if n := e.svc.Cleanup(ctx, now.Add(30*24*time.Hour)); n != 0 {
		t.Fatalf("deleted with an open task: %d", n)
	}
	if err := e.st.TaskPlatePrinted(ctx, one.Task.ID, 1); err != nil {
		t.Fatal(err)
	}
	if left := deleteAt(one.Project.ID).Sub(now); left < 14*24*time.Hour || left > 14*24*time.Hour+time.Minute {
		t.Fatalf("deleted in %v, want 14 days", left)
	}
	if at := deleteAt(cat.Project.ID); !at.IsZero() {
		t.Fatalf("a catalog product is deleted at %v", at)
	}
	if n := e.svc.Cleanup(ctx, now.Add(24*time.Hour)); n != 0 {
		t.Fatalf("deleted too early: %d", n)
	}
	if n := e.svc.Cleanup(ctx, now.Add(15*24*time.Hour)); n != 1 {
		t.Fatalf("not deleted: %d", n)
	}
	if _, err := e.st.GetProject(ctx, one.Project.ID); err == nil {
		t.Error("one-off still there")
	}
	if _, err := e.st.GetProject(ctx, cat.Project.ID); err != nil {
		t.Error("catalog product deleted")
	}
}

func TestPackFiles(t *testing.T) {
	for _, name := range []string{"pack/SKILL.md", "pack/REFERENCE.md", "pack/farm_intake.py"} {
		if b, err := Pack.ReadFile(name); err != nil || len(b) < 500 {
			t.Errorf("%s: %v (%d bytes)", name, err, len(b))
		}
	}
}

// A one-off order is linked to the catalog product of its name in its
// category, or to the one named by parent.
func TestOneOffParent(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	f := e.file("stamps.3mf", slicerProject(t, "Bambu Lab H2S", 1, false))
	stamp, err := e.svc.Receive(ctx, Meta{Category: "Stamp", Product: "Magic School", Variant: "upper"}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Receive(ctx, Meta{Category: "Cutter", Product: "Magic School", Variant: "big"}, []Upload{f}, nil); err != nil {
		t.Fatal(err)
	}
	one, err := e.svc.Receive(ctx, Meta{Category: "Stamp", Product: "Magic School", Variant: "custom", OneOff: true}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if one.Project.Parent == nil || one.Project.Parent.ID != stamp.Project.ID {
		t.Fatalf("order parent %+v, want the stamp %d", one.Project.Parent, stamp.Project.ID)
	}
	if p, _ := e.st.GetProject(ctx, one.Project.ID); p.ParentID != stamp.Project.ID {
		t.Fatalf("stored parent %d", p.ParentID)
	}
	named, err := e.svc.Receive(ctx, Meta{Category: "Stamp", Product: "Order Ivanov", Parent: "magic_school", OneOff: true}, []Upload{f}, nil)
	if err != nil || named.Project.Parent == nil || named.Project.Parent.ID != stamp.Project.ID {
		t.Fatalf("named parent %+v %v", named, err)
	}
	none, err := e.svc.Receive(ctx, Meta{Category: "Stamp", Product: "Order 5", Parent: "Nothing", OneOff: true}, []Upload{f}, nil)
	if err != nil || none.Project.Parent != nil || !strings.Contains(strings.Join(none.Warnings, "\n"), "parent") {
		t.Fatalf("unknown parent %+v %v", none, err)
	}
	alone, err := e.svc.Receive(ctx, Meta{Category: "Stamp", Product: "Order 6", OneOff: true}, []Upload{f}, nil)
	if err != nil || alone.Project.Parent != nil || strings.Contains(strings.Join(alone.Warnings, "\n"), "parent") {
		t.Fatalf("order of its own %+v %v", alone, err)
	}
}

// Every one-off send without an order number is a new order, whatever its
// name; the same order number goes to the same order; replace with a code
// changes that very product.
func TestOneOffAlwaysNew(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	f := e.file("custom.3mf", slicerProject(t, "Bambu Lab H2S", 1, false))
	a, err := e.svc.Receive(ctx, Meta{Product: "Custom name", OneOff: true}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.svc.Receive(ctx, Meta{Product: "custom NAME", OneOff: true, Replace: true}, []Upload{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Project.ID == b.Project.ID || !b.Project.Created || !strings.Contains(strings.Join(b.Warnings, "\n"), "replace ignored") {
		t.Fatalf("second custom of the same name: %+v %+v", a.Project, b)
	}

	// The order number.
	o, err := e.svc.Receive(ctx, Meta{Product: "Custom name", OneOff: true, Order: " #12  34 "}, []Upload{f}, nil)
	if err != nil || o.Project.Order != "#12 34" {
		t.Fatalf("order %+v %v", o, err)
	}
	if _, err := e.svc.Receive(ctx, Meta{Product: "Other", OneOff: true, Order: "#12 34"}, []Upload{f}, nil); code(err) != CodeExists {
		t.Fatalf("same order, same variant: %v", err)
	}
	same, err := e.svc.Receive(ctx, Meta{Product: "Other", OneOff: true, Order: "#12 34", Variant: "second"}, []Upload{f}, nil)
	if err != nil || same.Project.ID != o.Project.ID || same.Project.Created {
		t.Fatalf("same order, new variant: %+v %v", same, err)
	}
	if r, err := e.svc.Receive(ctx, Meta{Product: "x", OneOff: true, Order: "#12 34", Replace: true}, []Upload{f}, nil); err != nil || r.Project.ID != o.Project.ID || !r.Files[0].Replaced {
		t.Fatalf("same order replaced: %+v %v", r, err)
	}
	if _, err := e.svc.Receive(ctx, Meta{Product: "Cat", Order: "#1"}, []Upload{f}, nil); code(err) != CodeBadRequest {
		t.Fatalf("order on a catalog product: %v", err)
	}

	// replace with a code.
	r, err := e.svc.Receive(ctx, Meta{Product: "whatever", OneOff: true, ReplaceCode: strings.ToLower(a.Project.Code)}, []Upload{f}, nil)
	if err != nil || r.Project.ID != a.Project.ID || !r.Files[0].Replaced {
		t.Fatalf("replace by code: %+v %v", r, err)
	}
	if _, err := e.svc.Receive(ctx, Meta{Product: "Cat", ReplaceCode: a.Project.Code}, []Upload{f}, nil); code(err) != CodeBadRequest {
		t.Fatalf("catalog send naming a one-off: %v", err)
	}
	if _, err := e.svc.Receive(ctx, Meta{Product: "x", OneOff: true, ReplaceCode: "P9999"}, []Upload{f}, nil); code(err) != CodeBadRequest {
		t.Fatalf("unknown code: %v", err)
	}

	// JSON: replace as a bool or a code.
	var m Meta
	if err := json.Unmarshal([]byte(`{"product":"x","replace":"p0012","order":"7"}`), &m); err != nil || !m.Replace || m.ReplaceCode != "P0012" || m.Order != "7" {
		t.Fatalf("json code %+v %v", m, err)
	}
	if err := json.Unmarshal([]byte(`{"product":"x","replace":true}`), &m); err != nil || !m.Replace || m.ReplaceCode != "" {
		t.Fatalf("json bool %+v %v", m, err)
	}
	if err := json.Unmarshal([]byte(`{"product":"x","replace":5}`), &m); err == nil {
		t.Fatal("json number accepted")
	}
	if err := json.Unmarshal([]byte(`{"product":"x","replcae":true}`), &m); err == nil {
		t.Fatal("unknown field accepted")
	}
}
