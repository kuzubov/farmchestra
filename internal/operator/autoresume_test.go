package operator

import (
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func k2(state printer.State, in bool, r *printer.Runout) printer.Status {
	t := printer.Tray{Unit: 0, Slot: 1, Empty: !in}
	if in {
		t.Type, t.Color, t.Unverified = "PLA", "000000", true
	}
	return printer.Status{ID: "h2d", Online: true, Brand: "creality", State: state,
		AMS: []printer.AMSUnit{{ID: 0}}, Trays: []printer.Tray{t}, Runout: r}
}

func TestAutoResume(t *testing.T) {
	s, h, ctx := setup(t)
	t0 := time.Now()
	out := &printer.Runout{Slot: 1, Type: "PLA", Color: "000000", At: t0, Stopped: true, Faults: 1}
	step := func(st printer.Status, after time.Duration, want bool, state string) {
		t.Helper()
		h.UpdateStatus(st)
		s.onStatus(ctx, st)
		if got := s.resumeStep(st, t0.Add(after)); got != want {
			t.Fatalf("at %v: resume = %v, want %v", after, got, want)
		}
		a := s.autoState(st)
		if (a == nil) != (state == "") || a != nil && a.State != state {
			t.Fatalf("at %v: auto = %+v, want %q", after, a, state)
		}
	}
	step(k2(printer.StatePaused, false, out), 0, false, AutoWait)
	o, err := s.Overview(ctx)
	if err != nil || len(o.Tasks) != 1 || !o.Tasks[0].Runout || o.Tasks[0].Slot == nil || o.Tasks[0].Slot.Name != "1B" ||
		o.Tasks[0].Ask == nil || o.Tasks[0].Ask.PrevColor != "000000" {
		t.Fatalf("task: %+v, %v", o, err)
	}
	step(k2(printer.StatePaused, true, out), 60*time.Second, false, AutoSoon)
	step(k2(printer.StatePaused, false, out), 70*time.Second, false, AutoWait) // taken out again
	step(k2(printer.StatePaused, true, out), 80*time.Second, false, AutoSoon)
	step(k2(printer.StatePaused, true, out), 90*time.Second, false, AutoSoon)
	step(k2(printer.StatePaused, true, out), 95*time.Second, true, AutoResuming)
	step(k2(printer.StatePaused, true, out), 97*time.Second, false, AutoResuming) // once
	step(k2(printer.StatePrinting, true, nil), 200*time.Second, false, "")
	if len(s.resumes) != 0 || len(s.open) != 0 {
		t.Fatalf("left: %v %v", s.resumes, s.open)
	}
}

func TestAutoResumeGivesUp(t *testing.T) {
	t0 := time.Now()
	for name, late := range map[string]printer.Runout{
		"error":   {Slot: 1, At: t0, Stopped: true, Faults: 2},
		"timeout": {Slot: 1, At: t0, Stopped: true, Faults: 1},
	} {
		s, _, _ := setup(t)
		out := &printer.Runout{Slot: 1, At: t0, Stopped: true, Faults: 1}
		s.resumeStep(k2(printer.StatePaused, true, out), t0)
		if !s.resumeStep(k2(printer.StatePaused, true, out), t0.Add(20*time.Second)) {
			t.Fatal(name, "not resumed")
		}
		st := k2(printer.StatePaused, true, &late)
		for _, m := range []int{6, 7, 30} {
			if s.resumeStep(st, t0.Add(time.Duration(m)*time.Minute)) {
				t.Fatal(name, "tried again")
			}
		}
		if a := s.autoState(st); a == nil || a.State != AutoFailed || a.Note == "" {
			t.Fatalf("%s: %+v", name, a)
		}
	}
}

// The farm never ends a pause that is not for a runout, nor one a person ends.
func TestAutoResumeNotOthers(t *testing.T) {
	s, _, _ := setup(t)
	t0 := time.Now()
	never := func(name string, st printer.Status) {
		t.Helper()
		for i := 0; i < 5; i++ {
			if s.resumeStep(st, t0.Add(time.Duration(i)*time.Minute)) {
				t.Fatal(name)
			}
		}
	}
	never("a pause by a person", k2(printer.StatePaused, true, nil))
	never("paused while the tail prints", k2(printer.StatePaused, true, &printer.Runout{Slot: 1, At: t0}))
	hand := k2(printer.StatePaused, true, &printer.Runout{Slot: 1, At: t0, Stopped: true})
	hand.Resuming = true
	never("a person resumes", hand)
	hand.Resuming = false
	never("and it stopped again", hand)
}
