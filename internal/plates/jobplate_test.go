package plates

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// A plate set while a print runs is recorded as the plate of that print; a
// plate set with no print running changes no print.
func TestPlateOfRunningPrint(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	m := New(log, st, h, nil, nil, nil)
	ctx := context.Background()

	done := &store.Job{PrinterID: "p1", Name: "before", StartedAt: time.Now().Add(-2 * time.Hour)}
	if err := st.StartJob(ctx, done); err != nil {
		t.Fatal(err)
	}
	if err := st.EndJob(ctx, done.ID, "finished", "", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Set(ctx, "p1", "textured_pei"); err != nil {
		t.Fatal(err)
	}
	j := &store.Job{PrinterID: "p1", Name: "now", StartedAt: time.Now()}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Set(ctx, "p1", "supertack"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{done.ID: "", j.ID: "supertack"} {
		u, err := st.JobUsageOf(ctx, id)
		if err != nil || u == nil || u.BuildPlate != want {
			t.Errorf("job %d: %+v %v, want plate %q", id, u, err, want)
		}
	}
}

// The plate itself: the one plate of a type a printer has is taken without
// asking; a plate named by a person moves off the printer it was on; a
// print counts on the plate and side under it.
func TestPlateUnits(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(log, st)
	h.Register(printer.Config{ID: "p1"})
	h.Register(printer.Config{ID: "p2"})
	m := New(log, st, h, nil, nil, nil)
	ctx := context.Background()

	s1 := &store.PlateUnit{Type: "supertack", Name: "S1", Sides: 2, HomePrinter: "p1"}
	s2 := &store.PlateUnit{Type: "supertack", Name: "S2", Sides: 2}
	t1 := &store.PlateUnit{Type: "textured_pei", Name: "T1", Sides: 2}
	t2 := &store.PlateUnit{Type: "textured_pei", Name: "T2", Sides: 2}
	for _, u := range []*store.PlateUnit{s1, s2, t1, t2} {
		if err := st.AddPlateUnit(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddPlateUnit(ctx, &store.PlateUnit{Type: "engineering", Name: "X", Mark: "m1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddPlateUnit(ctx, &store.PlateUnit{Type: "engineering", Name: "Y", Mark: "m1"}); err != store.ErrMarkTaken {
		t.Errorf("mark twice: %v", err)
	}

	// p1 owns S1: reading SuperTack there is S1.
	p, err := m.Set(ctx, "p1", "supertack")
	if err != nil || p.Unit != s1.ID || p.UnitHow != "only" {
		t.Fatalf("p1 supertack: %+v %v", p, err)
	}
	// Two textured plates belong to no printer: not known which.
	if p, _ := m.Set(ctx, "p2", "textured_pei"); p.Unit != 0 {
		t.Errorf("p2 textured: %+v", p)
	}
	// Named by hand with its side; S1 moves from p1 to p2.
	if p, err := m.SetUnit(ctx, "p2", s1.ID, 2, "manual"); err != nil || p.Type != "supertack" || p.Side != 2 {
		t.Fatalf("p2 S1: %+v %v", p, err)
	}
	if o, _ := h.Get("p1"); o.Plate.Unit != 0 {
		t.Errorf("S1 still on p1: %+v", o.Plate)
	}
	// The same type read again keeps the plate and side.
	if p, _ := m.Set(ctx, "p2", "supertack"); p.Unit != s1.ID || p.Side != 2 || p.UnitHow != "kept" {
		t.Errorf("read again: %+v", p)
	}
	j := &store.Job{PrinterID: "p2", Name: "a", StartedAt: time.Now().Add(-time.Hour)}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJobPlan(ctx, j.ID, store.JobPlan{BuildPlate: "supertack", PlateUnit: s1.ID, PlateSide: 2,
		Filaments: []store.JobFilament{{Filament: 1, Type: "PLA", EstG: 40}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.EndJob(ctx, j.ID, "finished", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	uses, err := st.PlateUses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u := uses[s1.ID]
	if u == nil || u.Total.Prints != 1 || u.Total.Finished != 1 || u.Total.Grams["PLA"] != 40 || len(u.Sides) != 1 || u.Sides[0].Side != 2 || u.Total.Hours < 0.9 {
		t.Errorf("use of S1: %+v", u)
	}
	if err := st.DeletePlateUnit(ctx, s1.ID); err == nil {
		t.Error("deleted a plate with prints")
	}
	// Thrown away: off the printer.
	if err := st.RetirePlateUnit(ctx, s1.ID, time.Now(), "lost adhesion"); err != nil {
		t.Fatal(err)
	}
	m.UnitChanged(ctx, s1.ID)
	if o, _ := h.Get("p2"); o.Plate.Unit != 0 || o.Plate.Type != "supertack" {
		t.Errorf("retired plate still on p2: %+v", o.Plate)
	}
	if _, err := m.SetUnit(ctx, "p1", s1.ID, 1, "manual"); err == nil {
		t.Error("a thrown away plate set on a printer")
	}
	// S2 is now the one SuperTack of the farm: it moves between the
	// printers without asking, also while the other still shows it.
	if p, _ := m.Set(ctx, "p1", "supertack"); p.Unit != s2.ID {
		t.Errorf("p1 supertack after S1 thrown away: %+v", p)
	}
	if p, _ := m.Set(ctx, "p2", "textured_pei"); p.Unit != 0 {
		t.Errorf("p2 textured, T1 and T2 free: %+v", p)
	}
	if p, _ := m.Set(ctx, "p2", "supertack"); p.Unit != s2.ID {
		t.Errorf("p2 supertack: %+v", p)
	}
	if o, _ := h.Get("p1"); o.Plate.Unit != 0 {
		t.Errorf("S2 still on p1: %+v", o.Plate)
	}
}
