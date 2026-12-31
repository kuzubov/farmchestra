package plates

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
)

type looker struct {
	printer.Driver
	look func(ctx context.Context, textured bool) (bool, error)
}

func (l looker) CheckBed(ctx context.Context, textured bool) (bool, error) {
	return l.look(ctx, textured)
}

func TestBedFree(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.New(log, nil)
	h.Register(printer.Config{ID: "p1"})
	ctx := context.Background()
	calls := 0
	found, fail := false, error(nil)
	var textured bool
	d := looker{look: func(_ context.Context, tex bool) (bool, error) { calls++; textured = tex; return found, fail }}
	m := New(log, nil, h, only{d}, nil, nil)
	ready := printer.Status{ID: "p1", Online: true, State: printer.StateIdle, SeesBed: true}

	// Printers that cannot look are not asked, the person's word counts.
	for _, change := range []func(*printer.Status){
		func(s *printer.Status) { s.Online = false },
		func(s *printer.Status) { s.SeesBed = false },
		func(s *printer.Status) { s.State = printer.StatePrinting },
	} {
		s := ready
		change(&s)
		h.UpdateStatus(s)
		if err := m.BedFree(ctx, "p1"); err != nil || calls != 0 {
			t.Fatalf("%+v: err %v, %d checks", s.State, err, calls)
		}
	}
	h.UpdateStatus(ready)
	h.SetPlate("p1", &printer.PlateState{Type: "textured_pei"})
	if err := m.BedFree(ctx, "p1"); err != nil || calls != 1 || !textured {
		t.Errorf("empty bed: %v, %d checks, textured %v", err, calls, textured)
	}
	found = true
	if err := m.BedFree(ctx, "p1"); !errors.Is(err, ErrOnBed) {
		t.Errorf("a part on the bed: %v", err)
	}
	found, fail = false, errors.New("no answer")
	if err := m.BedFree(ctx, "p1"); err == nil || errors.Is(err, ErrOnBed) {
		t.Errorf("no answer: %v", err)
	}
	// An error of the printer ends the check at once.
	m.drivers = only{looker{look: func(ctx context.Context, _ bool) (bool, error) {
		s := ready
		s.PrintError = "0300_4000"
		h.UpdateStatus(s)
		<-ctx.Done()
		return false, ctx.Err()
	}}}
	start := time.Now()
	var stopped *StoppedError
	if err := m.BedFree(ctx, "p1"); !errors.As(err, &stopped) || time.Since(start) > 5*time.Second {
		t.Errorf("printer error: %v after %v", err, time.Since(start))
	}
}

// reader looks at its bed and reads its plate; it notes what it was asked.
type reader struct {
	printer.Driver
	found bool
	fail  error
	did   []string
}

func (r *reader) CheckBed(context.Context, bool) (bool, error) {
	r.did = append(r.did, "look")
	return r.found, r.fail
}

func (r *reader) ReadPlate(context.Context, bool) error {
	r.did = append(r.did, "read")
	return errors.New("not read")
}

// Before the printer reads its plate (homing, head low over the bed) it looks
// whether something is there, unless that is known.
func TestLookBeforeRead(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.New(log, nil)
	h.Register(printer.Config{ID: "p1"})
	r := &reader{}
	m := New(log, nil, h, only{r}, nil, nil)
	told := 0
	m.OnBed = func(context.Context, string) { told++ }
	idle := printer.Status{ID: "p1", Online: true, State: printer.StateIdle, SeesBed: true, ReadsPlate: true}
	h.UpdateStatus(idle)
	run := func(what string, want ...string) error {
		t.Helper()
		r.did = nil
		_, err := m.Read(context.Background(), "p1")
		if len(r.did) != len(want) {
			t.Fatalf("%s: did %v, want %v", what, r.did, want)
		}
		for i := range want {
			if r.did[i] != want[i] {
				t.Fatalf("%s: did %v, want %v", what, r.did, want)
			}
		}
		return err
	}

	r.found = true
	if err := run("something there", "look"); !errors.Is(err, ErrOnBed) || told != 1 {
		t.Errorf("something there: %v, told %d times", err, told)
	}
	m.Vouch("p1")
	run("a person vouched", "read")
	busy := idle
	busy.State = printer.StatePrinting
	m.printing(busy)
	run("printed since", "look")
	r.found, r.fail = false, errors.New("no answer")
	run("nothing known", "look")
	r.fail = nil
	run("empty", "look", "read")
	run("seen empty a moment ago", "read")
	m.emptyAt["p1"] = time.Now().Add(-emptyFor - time.Second)
	run("seen empty long ago", "look", "read")
}
