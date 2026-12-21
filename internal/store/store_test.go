package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestResolvePrinterIDsAndLabels(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	a := printer.Config{Host: "192.168.1.2", Brand: "bambu"}
	b := printer.Config{Host: "192.168.1.12", Brand: "klipper"}
	c := printer.Config{Host: "192.168.1.13", Brand: "klipper", Label: "R1-2-03"}
	for _, p := range []*printer.Config{&a, &b, &c} {
		if err := s.ResolvePrinter(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if a.ID == "" || b.ID == "" || a.ID == b.ID {
		t.Fatalf("ids: %q %q", a.ID, b.ID)
	}
	if a.Label != "1" || b.Label != "2" || c.Label != "R1-2-03" {
		t.Errorf("labels: %q %q %q", a.Label, b.Label, c.Label)
	}

	// Next start: same host -> same id and label.
	again := printer.Config{Host: "192.168.1.12", Brand: "klipper"}
	if err := s.ResolvePrinter(ctx, &again); err != nil {
		t.Fatal(err)
	}
	if again.ID != b.ID || again.Label != "2" {
		t.Errorf("not stable: %+v vs %+v", again, b)
	}

	// Relabel: the id stays.
	again.Label = "R3-1-01"
	if err := s.ResolvePrinter(ctx, &again); err != nil || again.ID != b.ID {
		t.Errorf("relabel: %v %+v", err, again)
	}

	// A label used by another printer is rejected.
	clash := printer.Config{Host: "192.168.1.20", Label: "1"}
	if err := s.ResolvePrinter(ctx, &clash); err == nil {
		t.Error("label clash not detected")
	}
}

func TestMediaPathsFollowTheMediaFolder(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	s, err := Open(filepath.Join(base, "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	oldMedia := filepath.Join(base, "old", "media")
	file := filepath.Join(oldMedia, "p1", "job", "a.mp4")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("v"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A record written by an older version holds the full path.
	if _, err := s.db.Exec(`INSERT INTO media (printer_id, kind, name, source, path, size, created_at)
		VALUES ('p1', 'video', 'a.mp4', 'x', ?, 1, '2026-12-01T00:00:00Z')`, file); err != nil {
		t.Fatal(err)
	}
	if err := s.UseMediaDir(ctx, oldMedia); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT path FROM media`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "p1/job/a.mp4" {
		t.Fatalf("stored path %q", stored)
	}
	// After a move the same record points into the new folder.
	newMedia := filepath.Join(base, "new", "media")
	if err := s.UseMediaDir(ctx, newMedia); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListMedia(ctx, "", 0, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if want := filepath.Join(newMedia, "p1", "job", "a.mp4"); list[0].Path != want {
		t.Fatalf("path %q, want %q", list[0].Path, want)
	}
}

func TestGroups(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g := &Group{Name: "Big ones", PrinterIDs: []string{"p1", "p2", "p1"}}
	if err := s.SaveGroup(ctx, g); err != nil {
		t.Fatal(err)
	}
	if len(g.PrinterIDs) != 2 {
		t.Fatalf("members %v", g.PrinterIDs)
	}
	if err := s.SaveGroup(ctx, &Group{Name: "big ONES"}); !errors.Is(err, ErrGroupName) {
		t.Fatalf("duplicate name: %v", err)
	}
	g.PrinterIDs = []string{"p2"}
	g.Name = "Big"
	if err := s.SaveGroup(ctx, g); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePrinter(ctx, "p2"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListGroups(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Big" || len(list[0].PrinterIDs) != 0 {
		t.Fatalf("list %+v %v", list, err)
	}
	if err := s.DeleteGroup(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(ctx, g.ID); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestCategories(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := st.CreateCategory(ctx, " Cutters ")
	if err != nil || a.Name != "Cutters" {
		t.Fatalf("create %+v %v", a, err)
	}
	b, _ := st.CreateCategory(ctx, "Plates")
	if _, err := st.CreateCategory(ctx, "cutters"); err != ErrCategoryTaken {
		t.Errorf("duplicate: %v", err)
	}
	if _, err := st.CreateCategory(ctx, "  "); err != ErrCategoryName {
		t.Errorf("empty: %v", err)
	}
	if err := st.RenameCategory(ctx, b.ID, "Cutters"); err != ErrCategoryTaken {
		t.Errorf("rename onto taken: %v", err)
	}
	if err := st.RenameCategory(ctx, b.ID, "Plate molds"); err != nil {
		t.Fatal(err)
	}
	if err := st.OrderCategories(ctx, []int64{b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	p := &Project{Name: "x", Kind: ProjectPermanent, CategoryID: b.ID}
	if err := st.CreateProject(ctx, p, func(int64) string { return "x" }); err != nil {
		t.Fatal(err)
	}
	list, _ := st.ListCategories(ctx)
	if len(list) != 2 || list[0].Name != "Plate molds" || list[0].Projects != 1 || list[1].Projects != 0 {
		t.Fatalf("list %+v", list)
	}
	if err := st.DeleteCategory(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetProject(ctx, p.ID); got.CategoryID != 0 {
		t.Errorf("project keeps deleted category %d", got.CategoryID)
	}
	if err := st.DeleteCategory(ctx, b.ID); err != ErrCategoryNotFound {
		t.Errorf("delete again: %v", err)
	}
}

func TestTasks(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Stamps", Kind: "permanent"}
	if err := st.CreateProject(ctx, p, func(id int64) string { return "stamps" }); err != nil {
		t.Fatal(err)
	}
	a := &Task{ProjectID: p.ID, Sets: 2, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 2}, {Plate: 2, Copies: 2}}}
	b := &Task{ProjectID: p.ID, Variant: "50mm", Sets: 1, Colors: ColorsManual, Plates: []TaskPlate{{Plate: 1, Copies: 1}}}
	if st.CreateTask(ctx, a) != nil || st.CreateTask(ctx, b) != nil || b.Position != a.Position+1 {
		t.Fatalf("create %+v %+v", a, b)
	}
	if err := st.OrderTasks(ctx, []int64{b.ID}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListTasks(ctx, 10)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || len(list[1].Plates) != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
	// A job printed for a plate is linked and counts while it runs.
	j := &Job{PrinterID: "x", StartedAt: time.Now(), TaskID: b.ID, TaskPlate: 1}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if pr, _ := st.TaskPrinting(ctx); pr[b.ID][1] != 1 {
		t.Fatalf("printing %v", pr)
	}
	if id, plate, _ := st.JobTask(ctx, j.ID); id != b.ID || plate != 1 {
		t.Fatalf("job task %d %d", id, plate)
	}
	// The last copy printed: the task is done; more copies open it again.
	if err := st.TaskPlatePrinted(ctx, b.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, b.ID); got.Status != TaskDone || got.DoneAt.IsZero() || got.Plates[0].Done != 1 {
		t.Fatalf("done %+v", got)
	}
	if _, err := st.SetTaskPlate(ctx, b.ID, TaskPlate{Plate: 1, Copies: 3, Done: 1}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, b.ID); got.Status != TaskActive || got.Plates[0].ManualDone != 0 {
		t.Fatalf("reopened %+v", got)
	}
	// Done raised by hand: recorded, counted as set by hand; the same counts
	// again record nothing.
	e, err := st.SetTaskPlate(ctx, b.ID, TaskPlate{Plate: 1, Copies: 3, Done: 3}, "printed elsewhere", time.Now())
	if err != nil || e == nil || e.DoneFrom != 1 || e.DoneTo != 3 || e.CopiesFrom != 3 {
		t.Fatalf("edit %+v %v", e, err)
	}
	if e, err := st.SetTaskPlate(ctx, b.ID, TaskPlate{Plate: 1, Copies: 3, Done: 3}, "", time.Now()); err != nil || e != nil {
		t.Fatalf("no change %+v %v", e, err)
	}
	if got, _ := st.GetTask(ctx, b.ID); got.Status != TaskDone || got.Plates[0].ManualDone != 2 {
		t.Fatalf("by hand %+v", got)
	}
	if list, _ := st.ListTasks(ctx, 10); len(list) != 2 || list[1].Plates[0].ManualDone != 2 {
		t.Fatalf("list %+v", list)
	}
	if edits, _ := st.TaskPlateEdits(ctx, b.ID); len(edits) != 2 || edits[1].Reason != "printed elsewhere" {
		t.Fatalf("edits %+v", edits)
	}
	if _, err := st.SetTaskPlate(ctx, b.ID, TaskPlate{Plate: 9, Copies: 1}, "", time.Now()); err != ErrTaskPlateGone {
		t.Fatalf("plate gone %v", err)
	}
	// Deleting the product deletes its tasks.
	if err := st.DeleteProject(ctx, p.ID, DeletedByHand); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListTasks(ctx, 10); len(list) != 0 {
		t.Fatalf("left %+v", list)
	}
}

func TestPendingCleanups(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	add := func(result string, ended time.Time, cleanup string) int64 {
		j := &Job{PrinterID: "p1", Name: "x", StartedAt: ended.Add(-time.Hour)}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if err := st.EndJob(ctx, j.ID, result, "", ended); err != nil {
			t.Fatal(err)
		}
		if cleanup != "" {
			if err := st.SetJobCleanup(ctx, j.ID, cleanup); err != nil {
				t.Fatal(err)
			}
		}
		return j.ID
	}
	missed := add("finished", now.Add(-time.Hour), "")
	add("finished", now.Add(-time.Hour), "nothing to clean up")
	add("unknown", now.Add(-time.Hour), "")
	add("finished", now.Add(-100*time.Hour), "")
	open := &Job{PrinterID: "p1", StartedAt: now}
	if err := st.StartJob(ctx, open); err != nil {
		t.Fatal(err)
	}
	jobs, err := st.PendingCleanups(ctx, now.Add(-72*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].ID != missed {
		t.Fatalf("pending = %v, want only job %d", jobs, missed)
	}
}

func TestDeleteProjectRecord(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mk := func(name, kind string) *Project {
		p := &Project{Name: name, Kind: kind}
		if err := st.CreateProject(ctx, p, func(int64) string { return name }); err != nil {
			t.Fatal(err)
		}
		tk := &Task{ProjectID: p.ID, Sets: 1, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 1}}}
		if err := st.CreateTask(ctx, tk); err != nil {
			t.Fatal(err)
		}
		return p
	}
	never := mk("never", ProjectPermanent)
	printed := mk("printed", ProjectPermanent)
	oneOff := mk("oneoff", ProjectOneOff)
	for _, p := range []*Project{printed, oneOff} {
		if err := st.StartJob(ctx, &Job{PrinterID: "x", StartedAt: time.Now(), ProjectID: p.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeleteProject(ctx, never.ID, DeletedByHand); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(ctx, printed.ID, DeletedByHand); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(ctx, oneOff.ID, DeletedOneOff); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListTasks(ctx, 10); len(list) != 0 {
		t.Fatalf("tasks left %+v", list)
	}
	var jobs int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM print_jobs WHERE project_id IN (?, ?)`, printed.ID, oneOff.ID).Scan(&jobs)
	if jobs != 2 {
		t.Fatalf("print jobs kept %d, want 2", jobs)
	}
	got, err := st.DeletedProjects(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("records %+v %v (a project never printed leaves none)", got, err)
	}
	how := map[int64]string{}
	for _, d := range got {
		how[d.ProjectID] = d.How
		if d.Jobs != 1 || d.Tasks != 1 || d.Code == "" {
			t.Fatalf("record %+v", d)
		}
	}
	if how[printed.ID] != DeletedByHand || how[oneOff.ID] != DeletedOneOff {
		t.Fatalf("how %+v", how)
	}
}

func TestRejectJob(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Paper", Kind: ProjectPermanent}
	if err := st.CreateProject(ctx, p, func(int64) string { return "paper" }); err != nil {
		t.Fatal(err)
	}
	tk := &Task{ProjectID: p.ID, Sets: 1, Colors: ColorsFile, Plates: []TaskPlate{{Plate: 1, Copies: 1}, {Plate: 2, Copies: 0}}}
	if err := st.CreateTask(ctx, tk); err != nil {
		t.Fatal(err)
	}
	j := &Job{PrinterID: "x", StartedAt: time.Now(), TaskID: tk.ID, TaskPlate: 1}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := st.RejectJob(ctx, j.ID, "bad", time.Now()); err == nil {
		t.Fatal("a running print cannot be rejected")
	}
	if err := st.EndJob(ctx, j.ID, "finished", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.TaskPlatePrinted(ctx, tk.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, tk.ID); got.Status != TaskDone {
		t.Fatalf("done %+v", got)
	}
	// Found bad: the same job is marked, the plate is to print again.
	for range 2 { // twice counts once
		if err := st.RejectJob(ctx, j.ID, "Poor quality", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := st.GetTask(ctx, tk.ID)
	if got.Status != TaskActive || got.Plates[0].Done != 0 {
		t.Fatalf("taken back %+v", got)
	}
	if job, _ := st.GetJob(ctx, j.ID); job.Result != "finished" {
		t.Fatalf("the printer's result stays: %+v", job)
	}
	issues, _ := st.TaskIssues(ctx)
	if len(issues[tk.ID]) != 1 || issues[tk.ID][0].Result != JobRejected || issues[tk.ID][0].Reason != "Poor quality" {
		t.Fatalf("issues %+v", issues)
	}

	// The prints of the plate name the one found bad.
	prints, err := st.PlatePrints(ctx, tk.ID, 1)
	if err != nil || len(prints) != 1 || prints[0].RejectedAt.IsZero() || !prints[0].Reprint {
		t.Fatalf("plate prints %+v %v", prints, err)
	}
	// Taken back by mistake: good again, the plate done again.
	if err := st.UnrejectJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.UnrejectJob(ctx, j.ID); !errors.Is(err, ErrNotRejected) {
		t.Fatalf("second undo: %v", err)
	}
	if got, _ := st.GetTask(ctx, tk.ID); got.Status != TaskDone || got.Plates[0].Done != 1 {
		t.Fatalf("undone %+v", got)
	}
	// Marked bad without printing it again: the task stays done.
	if err := st.MarkJobBad(ctx, j.ID, "Layer shift", time.Now(), false); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, tk.ID); got.Status != TaskDone || got.Plates[0].Done != 1 {
		t.Fatalf("bad, not reprinted %+v", got)
	}
	if err := st.UnrejectJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(ctx, tk.ID); got.Plates[0].Done != 1 {
		t.Fatalf("undo of a mark without reprint changed the plate %+v", got)
	}
}

func TestSaveIdentityMovesHost(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &printer.Config{Brand: "bambu", Host: "192.168.1.11"}
	if err := st.AddPrinter(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveIdentity(ctx, cfg.ID, printer.Identity{IP: "192.168.1.9", ConfigHost: "192.168.1.11", UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var host string
	_ = st.db.QueryRow(`SELECT host FROM printers WHERE id = ?`, cfg.ID).Scan(&host)
	if host != "192.168.1.9" {
		t.Fatalf("host %q, want the address the printer was reached at", host)
	}
	// No address known: the record is kept.
	if err := st.SaveIdentity(ctx, cfg.ID, printer.Identity{Serial: "S", UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	_ = st.db.QueryRow(`SELECT host FROM printers WHERE id = ?`, cfg.ID).Scan(&host)
	if host != "192.168.1.9" {
		t.Fatalf("host %q", host)
	}
}

// Colour rule "same": the first print fixes a filament's colour, later ones
// cannot change it; a print that was not sent lets go of what it fixed.
func TestTaskColors(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Project{Name: "Cutters", Kind: "permanent"}
	if err := st.CreateProject(ctx, p, func(id int64) string { return "cutters" }); err != nil {
		t.Fatal(err)
	}
	tk := &Task{ProjectID: p.ID, Sets: 1, Colors: ColorsSame, Plates: []TaskPlate{{Plate: 1, Copies: 1}, {Plate: 2, Copies: 1}}}
	if err := st.CreateTask(ctx, tk); err != nil {
		t.Fatal(err)
	}
	blue, red, green := TaskColor{"PLA", "#0000FF"}, TaskColor{"PLA", "#FF0000"}, TaskColor{"PLA", "#00FF00"}
	set, err := st.FixTaskColors(ctx, tk.ID, map[int]TaskColor{1: blue})
	if err != nil || len(set) != 1 || set[1] != blue {
		t.Fatalf("first fix: %v %v", set, err)
	}
	set, _ = st.FixTaskColors(ctx, tk.ID, map[int]TaskColor{1: green, 2: red})
	if set[1] != blue || set[2] != red {
		t.Fatalf("second fix changed filament 1: %v", set)
	}
	if err := st.UnfixTaskColors(ctx, tk.ID, []int{2}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetTask(ctx, tk.ID)
	if len(got.ColorSet) != 1 || got.ColorSet[1] != blue {
		t.Fatalf("after unfix: %v", got.ColorSet)
	}
	list, _ := st.ListTasks(ctx, 10)
	if len(list) != 1 || list[0].ColorSet[1] != blue {
		t.Fatalf("list: %+v", list)
	}
	if err := st.ClearTaskColors(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.GetTask(ctx, tk.ID); len(got.ColorSet) != 0 {
		t.Fatalf("after reset: %v", got.ColorSet)
	}
	if _, err := st.FixTaskColors(ctx, 999, map[int]TaskColor{1: blue}); err != ErrTaskNotFound {
		t.Fatalf("unknown task: %v", err)
	}
}

// A one-off order linked to its catalog product keeps the link after the
// order is deleted (one-off cleanup).
func TestOrderParent(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	product := &Project{Name: "Magic School", Kind: ProjectPermanent}
	if err := st.CreateProject(ctx, product, func(int64) string { return "p" }); err != nil {
		t.Fatal(err)
	}
	order := &Project{Name: "Magic School", Kind: ProjectOneOff, ParentID: product.ID}
	if err := st.CreateProject(ctx, order, func(int64) string { return "o" }); err != nil {
		t.Fatal(err)
	}
	later := &Project{Name: "Order 2", Kind: ProjectOneOff}
	if err := st.CreateProject(ctx, later, func(int64) string { return "o2" }); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectParent(ctx, later.ID, product.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetProject(ctx, later.ID); got.ParentID != product.ID {
		t.Fatalf("parent %d", got.ParentID)
	}
	// An update keeps the link.
	p, _ := st.GetProject(ctx, order.ID)
	p.Notes = "x"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.Orders(ctx, product.ID); len(list) != 2 {
		t.Fatalf("orders %+v", list)
	}
	if err := st.StartJob(ctx, &Job{PrinterID: "x", StartedAt: time.Now(), ProjectID: order.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(ctx, order.ID, DeletedOneOff); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.Orders(ctx, product.ID); len(list) != 1 || list[0].ID != later.ID {
		t.Fatalf("orders after delete %+v", list)
	}
	gone, err := st.DeletedOrders(ctx, product.ID)
	if err != nil || len(gone) != 1 || gone[0].ProjectID != order.ID || gone[0].ParentID != product.ID {
		t.Fatalf("deleted orders %+v %v", gone, err)
	}
}

func TestPurchaseLinks(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Purchase{BoughtOn: "2026-12-01", Items: []PurchaseItem{
		{Kind: "plate", Product: "PEI", Qty: 3, Price: 30},
		{Kind: "nozzle", Product: "0.4 hardened", Qty: 2, Price: 20},
	}}
	if err := st.SavePurchase(ctx, p); err != nil {
		t.Fatal(err)
	}
	plateLine, nozzleLine := p.Items[0].ID, p.Items[1].ID
	u := &PlateUnit{Type: "textured_pei", Name: "S1", Sides: 2, PurchaseItemID: plateLine}
	if err := st.AddPlateUnit(ctx, u); err != nil {
		t.Fatal(err)
	}
	n := &Nozzle{PrinterID: "p1", Diameter: 0.4, Type: "hardened", InstalledAt: time.Now(), PurchaseItemID: nozzleLine}
	if err := st.InstallNozzle(ctx, n); err != nil {
		t.Fatal(err)
	}
	// Editing the order keeps the ids of the lines kept.
	p.Items[0].Price = 33
	p.Items = append(p.Items, PurchaseItem{Kind: "other", Product: "glue", Qty: 1})
	if err := st.SavePurchase(ctx, p); err != nil {
		t.Fatal(err)
	}
	if p.Items[0].ID != plateLine || p.Items[1].ID != nozzleLine {
		t.Fatalf("line ids changed: %d %d", p.Items[0].ID, p.Items[1].ID)
	}
	list, err := st.Purchases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := list[0].Items; got[0].Used != 1 || got[1].Used != 1 || got[2].Used != 0 {
		t.Fatalf("used: %+v", got)
	}
	// A line taken out of the order is forgotten on its plates.
	p.Items = p.Items[1:]
	if err := st.SavePurchase(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.PlateUnit(ctx, u.ID); got.PurchaseItemID != 0 {
		t.Fatalf("plate still points at a removed line: %d", got.PurchaseItemID)
	}
	if err := st.DeletePurchase(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	all, err := st.AllNozzles(ctx)
	if err != nil || len(all) != 1 || all[0].PurchaseItemID != 0 {
		t.Fatalf("nozzle after the order was deleted: %+v %v", all, err)
	}
}
