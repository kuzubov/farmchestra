package manage

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func TestUnits(t *testing.T) {
	for _, c := range []struct {
		result                 string
		rejected               bool
		pieces, good, progress int
		ok, bad                int
	}{
		{"finished", false, 0, 0, 100, 1, 0},
		{"finished", true, 0, 0, 100, 0, 1},
		{"failed", false, 0, 0, 40, 0, 1},
		{"finished", false, 5, 3, 100, 3, 2},
		{"finished", true, 5, 5, 100, 0, 5}, // the good ones stay in the record
		{"canceled", false, 5, 2, 80, 2, 3}, // some were saved
		{"canceled", false, 5, 0, 0, 0, 0},  // stopped before it printed
	} {
		if ok, bad := units(c.result, c.rejected, c.pieces, c.good, c.progress); ok != c.ok || bad != c.bad {
			t.Errorf("%+v: %d good, %d bad", c, ok, bad)
		}
	}
}

// The prints of series count in finished products, and a plate shared by
// several products is divided between them, also when its task is gone.
func TestSeriesInReports(t *testing.T) {
	st, m := open(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	m.now = func() time.Time { return start.Add(48 * time.Hour) }
	pc := &printer.Config{Label: "1", Name: "one", Model: "Bambu Lab H2S"}
	if err := st.AddPrinter(ctx, pc); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveCostSettings(ctx, CostSettings{FilamentKg: 10, KWhPrice: 1, Watts: map[string]float64{pc.Model: 100}}); err != nil {
		t.Fatal(err)
	}
	project := func(name string) int64 {
		p := &store.Project{Name: name}
		if err := st.CreateProject(ctx, p, func(int64) string { return name }); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	heart, star, mix := project("Heart"), project("Star"), project("Heart + Star")
	task := &store.Task{ProjectID: mix, Sets: 1, Pieces: 6, Colors: store.ColorsFile, Plates: []store.TaskPlate{{Plate: 1, Copies: 6}},
		Kinds: []store.TaskKind{{Name: "Heart", ProjectID: heart, Pieces: 2}, {Name: "Star", ProjectID: star, Variant: "50mm", Pieces: 4}}}
	if err := st.CreateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	// run records a print of an hour and 100 g with the good ones of each kind.
	hour := 0
	run := func(j store.Job, result string, good int, kinds []int) {
		t.Helper()
		j.PrinterID, j.Name, j.StartedAt = pc.ID, "x", start.Add(time.Duration(hour)*time.Hour)
		hour += 2
		if err := st.StartJob(ctx, &j); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobPlan(ctx, j.ID, store.JobPlan{Plate: 1, Filaments: []store.JobFilament{{Filament: 1, Type: "PLA", Color: "#FFFFFF", EstG: 100}}}); err != nil {
			t.Fatal(err)
		}
		if err := st.EndJob(ctx, j.ID, result, "", j.StartedAt.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobOutcome(ctx, j.ID, 0, -1, 100, []store.JobFilament{{Filament: 1, UsedG: 100, UsedSource: "slicer"}}); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobGood(ctx, j.ID, good, kinds); err != nil {
			t.Fatal(err)
		}
	}
	run(store.Job{ProjectID: heart, TaskPieces: 5}, "finished", 4, nil)
	run(store.Job{ProjectID: heart, TaskPieces: 5}, "failed", 0, nil)
	// 2 hearts of 30 g and 4 stars of 10 g: 60 % and 40 % of the plate.
	run(store.Job{ProjectID: mix, TaskID: task.ID, TaskPlate: 1, TaskPieces: 6, TaskKinds: []int{2, 4}, TaskKindG: []float64{30, 10}},
		"finished", 0, []int{2, 3})
	if err := st.DeleteTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}

	close := func(a, b float64) bool { return math.Abs(a-b) < 0.011 }
	from, to := start.Add(-time.Hour), start.Add(24*time.Hour)
	r, err := m.Cost(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	// A print costs 1.00 of filament and 0.10 of electricity.
	tot := r.Total
	if tot.Prints != 3 || tot.Good != 2 || tot.Failed != 1 || tot.Units != 9 || tot.BadUnits != 7 {
		t.Errorf("total %+v", tot)
	}
	// Lost: a fifth of the first, all of the second, a quarter of the stars.
	if !close(tot.Total, 3.30) || !close(tot.PerGood, 0.37) || !close(tot.Waste, 0.22+1.10+0.11) {
		t.Errorf("money %+v", tot)
	}
	by := map[int64]CostProject{}
	for _, p := range r.Projects {
		by[p.ID] = p
	}
	if len(by) != 2 || by[star].Name != "Star" {
		t.Fatalf("projects %+v", r.Projects)
	}
	if s := by[heart].Sum; s.Prints != 3 || s.Units != 6 || s.BadUnits != 6 || !close(s.Total, 2.86) || !close(s.Grams, 260) {
		t.Errorf("hearts %+v", s)
	}
	v := by[star].Variants[0]
	if v.Name != "50mm" || v.Sum.Units != 3 || !close(v.Sum.Total, 0.44) || v.Copy.Copies != 3 || !close(v.Copy.Total, 0.15) || !v.Prints[0].Shared {
		t.Errorf("stars %+v", v)
	}

	f, err := m.Failures(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if f.Total.Prints != 3 || f.Total.Bad != 1 || f.Total.Units != 16 || f.Total.BadUnits != 7 || !close(f.Total.Rate, 0.438) {
		t.Errorf("failures %+v", f.Total)
	}
	if len(f.List) != 3 || f.List[0].Kind != "part" || f.List[0].BadPieces != 1 || f.List[0].Reason != PartBad || f.List[1].Kind != "failed" {
		t.Errorf("list %+v", f.List)
	}
	for _, p := range f.Projects {
		if (p.Name == "Heart" && p.BadUnits != 6) || (p.Name == "Star" && (p.BadUnits != 1 || p.Units != 4)) || p.Name == "Heart + Star" {
			t.Errorf("failures of %+v", p)
		}
	}

	rep, err := m.Report(ctx, "2026-12")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Total.Prints != 3 || rep.Total.Products != 9 || rep.Total.BadProducts != 7 {
		t.Errorf("month %+v", rep.Total)
	}

	s, err := m.Summary(ctx, star)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Variants) != 1 || s.Variants[0].Sets != 3 || !close(s.Own.Grams, 40) {
		t.Errorf("summary of the stars %+v", s)
	}
	if s, err = m.Summary(ctx, mix); err != nil || len(s.Variants) != 1 || s.Own.Prints != 1 {
		t.Errorf("summary of the mixed plate %+v %v", s, err)
	}
}
