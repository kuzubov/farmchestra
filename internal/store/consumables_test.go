package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestConsumableWork(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t0 := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	// print adds an ended print of one hour; slots are AMS slot (unit 0) -> grams.
	print := func(at time.Time, slots map[int]float64) {
		j := &Job{PrinterID: "h2d", StartedAt: at}
		if err := st.StartJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		var plan JobPlan
		var used []JobFilament
		n := 0
		for slot, g := range slots {
			n++
			plan.Filaments = append(plan.Filaments, JobFilament{Filament: n, Type: "PLA", Unit: 0, Slot: slot})
			used = append(used, JobFilament{Filament: n, UsedG: g, UsedSource: UsedSlicer, RemainEndG: -1, RemainEndPct: -1})
		}
		if err := st.SetJobPlan(ctx, j.ID, plan); err != nil {
			t.Fatal(err)
		}
		if err := st.EndJob(ctx, j.ID, "finished", "", at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := st.SetJobOutcome(ctx, j.ID, 0, -1, 100, used); err != nil {
			t.Fatal(err)
		}
	}
	print(t0.Add(-time.Hour), map[int]float64{1: 500}) // before: not counted
	tube := &Consumable{PrinterID: "h2d", Name: TubeName, OnSlot: true, Unit: 0, Slot: 1, LimitKg: 50, InstalledAt: t0}
	wiper := &Consumable{PrinterID: "h2d", Name: "Wiper", LimitH: 300, InstalledAt: t0}
	if st.InstallConsumable(ctx, tube) != nil || st.InstallConsumable(ctx, wiper) != nil {
		t.Fatal("install")
	}
	print(t0.Add(time.Hour), map[int]float64{1: 100})
	print(t0.Add(3*time.Hour), map[int]float64{1: 10, 2: 20})
	print(t0.Add(5*time.Hour), map[int]float64{2: 40}) // not through slot 1

	list, err := st.Consumables(ctx, "h2d")
	if err != nil || len(list) != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
	for _, c := range list {
		switch c.ID {
		case tube.ID:
			if c.Prints != 2 || c.UsedG != 110 || c.PrintS != 7200 {
				t.Errorf("tube %+v", c)
			}
		case wiper.ID:
			if c.Prints != 3 || c.UsedG != 170 {
				t.Errorf("wiper %+v", c)
			}
		}
	}

	// Tube changed: the old one is taken off, the new one counts from now.
	newTube := &Consumable{PrinterID: "h2d", Name: "ptfe TUBE", OnSlot: true, Unit: 0, Slot: 1, InstalledAt: t0.Add(6 * time.Hour)}
	if old, _ := st.LastConsumable(ctx, "h2d", newTube.Name, true, 0, 1); old == nil || old.LimitKg != 50 {
		t.Fatalf("last %+v", old)
	}
	if err := st.InstallConsumable(ctx, newTube); err != nil {
		t.Fatal(err)
	}
	print(t0.Add(7*time.Hour), map[int]float64{1: 5})
	list, _ = st.Consumables(ctx, "h2d")
	on := 0
	for _, c := range list {
		if c.RemovedAt.IsZero() {
			on++
		}
		if c.ID == newTube.ID && c.UsedG != 5 {
			t.Errorf("new tube %+v", c)
		}
		if c.ID == tube.ID && (c.RemovedAt.IsZero() || c.UsedG != 110) {
			t.Errorf("old tube %+v", c)
		}
	}
	if on != 2 {
		t.Fatalf("%d on, want 2", on)
	}
	if st.RemoveConsumable(ctx, wiper.ID, time.Now()) != nil || st.RemoveConsumable(ctx, wiper.ID, time.Now()) == nil {
		t.Fatal("remove twice")
	}
	if st.DeleteConsumable(ctx, wiper.ID) != nil {
		t.Fatal("delete")
	}
}
