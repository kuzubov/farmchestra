package launch

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/printer"
)

type checker struct{ err error }

func (c checker) Read(context.Context, string) (*printer.PlateState, error) { return nil, c.err }

// A plate that could not be read is no reason to stop when the farm knows it,
// but an error of the printer is: prints may still be on the bed.
func TestPrinterErrorStopsPreparing(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := hub.New(log, nil)
	h.Register(printer.Config{ID: "p1"})
	h.UpdateStatus(printer.Status{ID: "p1", Online: true, ReadsPlate: true})
	h.SetPlate("p1", &printer.PlateState{Type: "supertack"})
	s := &Sender{log: log, hub: h, plates: checker{errors.New("not read")}}
	if err := s.checkPlate(context.Background(), "p1"); err != nil {
		t.Errorf("known plate: %v", err)
	}
	s.plates = checker{&plates.StoppedError{Text: "Z axis homing failed."}}
	if err := s.checkPlate(context.Background(), "p1"); err == nil {
		t.Error("the printer stopped with an error, the preparation went on")
	}
	s.plates = checker{plates.ErrOnBed}
	if err := s.checkPlate(context.Background(), "p1"); err == nil {
		t.Error("something is on the bed, the preparation went on")
	}
}
