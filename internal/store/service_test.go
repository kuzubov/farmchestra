package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceOrders(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t0 := time.Now().Add(-10 * 24 * time.Hour).UTC().Truncate(time.Second)
	j := &Job{PrinterID: "h2d", StartedAt: t0.Add(time.Hour)}
	if err := st.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := st.EndJob(ctx, j.ID, "finished", "", t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	oil := &ServiceJob{PrinterID: "h2d", Name: "Oil rails", EveryH: 4, EveryDays: 30, Since: t0}
	if err := st.AddServiceJob(ctx, oil); err != nil {
		t.Fatal(err)
	}
	wiper := &Consumable{PrinterID: "h2d", Name: "Wiper", LimitH: 300, InstalledAt: t0}
	if err := st.InstallConsumable(ctx, wiper); err != nil {
		t.Fatal(err)
	}
	jobs, err := st.ServiceJobs(ctx, "h2d")
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if g := jobs[0]; g.Prints != 1 || g.PrintS != 7200 || g.Due < 0.49 || g.Due > 0.51 {
		t.Fatalf("work %+v", g)
	}
	today := Today()
	future := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	o := &ServiceOrder{PrinterID: "h2d", Day: future, Items: []ServiceItem{
		{Kind: ServiceItemJob, RefID: oil.ID, Name: oil.Name}, {Kind: ServiceItemPart, RefID: wiper.ID, Name: "Replace Wiper"}}}
	if err := st.AddServiceOrder(ctx, o); err != nil {
		t.Fatal(err)
	}
	if h, _ := st.ServiceHeld(ctx, today); len(h) != 0 {
		t.Fatalf("held before its day: %v", h)
	}
	if err := st.SetServiceOrder(ctx, o.ID, today, "all"); err != nil {
		t.Fatal(err)
	}
	if h, _ := st.ServiceHeld(ctx, today); h["h2d"] != o.ID {
		t.Fatalf("not held on its day: %v", h)
	}
	if jobs, _ := st.ServiceJobs(ctx, "h2d"); jobs[0].OrderID != o.ID {
		t.Fatal("job not tied to the open order")
	}
	done := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	if err := st.TickServiceItem(ctx, o.Items[0].ID, done); err != nil {
		t.Fatal(err)
	}
	if err := st.TickServiceItem(ctx, o.Items[1].ID, done); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishServiceOrder(ctx, o.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishServiceOrder(ctx, o.ID, time.Now()); err != ErrOrderClosed {
		t.Fatalf("second finish: %v", err)
	}
	if err := st.TickServiceItem(ctx, o.Items[0].ID, time.Time{}); err != ErrOrderClosed {
		t.Fatalf("tick after finish: %v", err)
	}
	if h, _ := st.ServiceHeld(ctx, today); len(h) != 0 {
		t.Fatalf("held after finish: %v", h)
	}
	jobs, _ = st.ServiceJobs(ctx, "h2d")
	if g := jobs[0]; g.Prints != 0 || g.Due > 0.01 || len(g.Done) != 1 || g.Done[0].OrderID != o.ID || g.OrderID != 0 {
		t.Fatalf("after service %+v", g)
	}
	parts, _ := st.Consumables(ctx, "h2d")
	if len(parts) != 2 || !parts[0].RemovedAt.IsZero() || parts[0].LimitH != 300 || parts[1].RemovedAt.IsZero() {
		t.Fatalf("wiper not replaced: %+v", parts)
	}
	list, err := st.ServiceOrders(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(list) != 1 || list[0].FinishedAt.IsZero() || len(list[0].Items) != 2 {
		t.Fatalf("orders %+v %v", list, err)
	}
	if err := st.DeleteServiceOrder(ctx, o.ID); err != ErrOrderClosed {
		t.Fatalf("delete finished: %v", err)
	}
}
