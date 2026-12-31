package plates

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// failing is a printer whose homing fails while it reads its plate.
type failing struct {
	printer.Driver
	read func()
}

func (f failing) ReadPlate(context.Context, bool) error { f.read(); return nil }

type only struct{ d printer.Driver }

func (o only) Driver(string) (printer.Driver, bool) { return o.d, true }

type noCamera struct{ t *testing.T }

func (c noCamera) FreshSnapshot(context.Context, string) ([]byte, time.Time, error) {
	c.t.Error("the camera was asked after the printer had stopped with an error")
	return nil, time.Time{}, errors.New("no camera")
}

// Prints left on the bed: homing fails, the printer reports an error. The
// check ends at once (not after its full time) and the camera is not asked.
// An error shown since before the check does not end it.
func TestPrinterStopsThePlateCheck(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, before := range []string{"", "0500_4001"} {
		h := hub.New(log, st)
		h.Register(printer.Config{ID: "p1"})
		s := printer.Status{ID: "p1", Online: true, State: printer.StateIdle, ReadsPlate: true, PrintError: before}
		h.UpdateStatus(s)
		var failedAt time.Time
		d := failing{read: func() {
			time.AfterFunc(1200*time.Millisecond, func() {
				failedAt = time.Now()
				s.PrintError = "0300_4000"
				h.UpdateStatus(s)
			})
		}}
		_, err = New(log, st, h, only{d}, noCamera{t}, nil).Read(context.Background(), "p1")
		var stopped *StoppedError
		if !errors.As(err, &stopped) || stopped.Text == "" {
			t.Fatalf("before %q: got %v, want a StoppedError", before, err)
		}
		if failedAt.IsZero() || time.Since(failedAt) > 5*time.Second {
			t.Errorf("before %q: ended before the error or long after it", before)
		}
	}
}
