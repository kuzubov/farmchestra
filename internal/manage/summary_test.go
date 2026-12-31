package manage

import (
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// Sets are whole copies of a variant: one good print of every plate.
func TestSummarizeSets(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	job := func(id int64, path string, plate int, result string, rejected bool) store.CostJob {
		return store.CostJob{ID: id, ProjectPath: path, Plate: plate, Result: result, Rejected: rejected,
			Start: at, End: at.Add(time.Hour)}
	}
	up, low := "slicer/upper/u.3mf", "slicer/lower/l.3mf"
	jobs := []store.CostJob{
		job(1, up, 1, "finished", false),
		job(2, up, 2, "finished", false),
		job(3, up, 1, "finished", false),
		job(4, up, 2, "failed", false),
		job(5, up, 2, "finished", true), // came out bad
		job(6, low, 1, "finished", false),
	}
	grams := map[int64]float64{1: 10, 2: 20, 3: 10, 4: 5, 5: 20, 6: 30}
	got := summarize(partsOf(jobs, nil, nil), grams, map[string]int{up: 2, low: 3})
	if len(got) != 2 || got[0].Name != "lower" || got[1].Name != "upper" {
		t.Fatalf("variants %+v", got)
	}
	u := got[1]
	if u.Plates != 2 || u.Prints != 5 || u.Good != 3 || u.Failed != 2 || u.Sets != 1 || u.Grams != 65 || u.Hours != 5 {
		t.Errorf("upper %+v", u)
	}
	// Lower has 3 plates, only plate 1 printed: no whole set yet.
	if l := got[0]; l.Plates != 3 || l.Sets != 0 || l.Good != 1 {
		t.Errorf("lower %+v", l)
	}
	// A deleted order: plates not known, the plates printed count.
	if o := summarize(partsOf(jobs[5:], nil, nil), grams, nil); len(o) != 1 || o[0].Plates != 1 || o[0].Sets != 1 {
		t.Errorf("order without files %+v", o)
	}
}
