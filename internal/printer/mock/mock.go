// Package mock is a simulated printer for testing the server and UI without hardware.
package mock

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
)

// Every percentStep ticks the print advances by 1 percent; like a real printer it
// reports integer percent and whole minutes left.
const percentStep = 3

// Driver simulates a printer cycling through idle -> printing -> finished.
// It also accepts commands (pause, resume, stop, light).
type Driver struct {
	// chips are the spools with a chip whose slots were described otherwise,
	// by unit and slot: a real AMS forgets the chip too until it reads it again.
	chips map[[2]int]printer.Tray

	cfg  printer.Config
	tick time.Duration

	mu   sync.Mutex
	st   printer.Status
	sink printer.Sink

	// Model printers (see model.go): files uploaded and the running print.
	files   map[string]projects.Meta
	started time.Time
	printS  int
}

// New creates a simulated printer.
func New(cfg printer.Config) *Driver {
	return &Driver{cfg: cfg, tick: time.Second, files: map[string]projects.Meta{}}
}

func (d *Driver) ID() string { return d.cfg.ID }

func (d *Driver) Run(ctx context.Context, sink printer.Sink) error {
	colors := []string{"FFFFFF", "000000", "E53935", "1E88E5"}
	types := []string{"PLA", "PLA", "PETG", "PLA"}
	trays := make([]printer.Tray, 4)
	for i := range trays {
		trays[i] = printer.Tray{Unit: 0, Slot: i, Extruder: 0, Type: types[i], Color: colors[i],
			RemainPct: 30 + rand.IntN(70), RemainG: -1, RFID: i < 2}
	}

	d.mu.Lock()
	d.sink = sink
	d.st = printer.NewStatus(d.cfg)
	d.st.ProductName = "Simulated printer"
	d.st.Online = true
	d.st.State = printer.StateIdle
	d.st.Trays = trays
	d.st.AMS = []printer.AMSUnit{{ID: 0, Name: "AMS (simulated)", Humidity: 20, Extruder: 0}}
	d.st.Extruders = []printer.Extruder{{ID: 0, NozzleDiameter: 0.4}}
	d.st.Light = "off"
	d.st.Recording = "on" // like a new printer: recording on until the farm turns it off
	if d.cfg.Model != "" {
		modelSetup(&d.st, d.cfg.Model)
	}
	d.mu.Unlock()

	job, idleTicks, printTicks := 0, 0, 0
	t := time.NewTicker(d.tick)
	defer t.Stop()
	for {
		d.publish()
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}

		d.mu.Lock()
		if d.cfg.Model != "" {
			d.modelTick()
			d.mu.Unlock()
			continue
		}
		st := &d.st
		switch st.State {
		case printer.StateIdle, printer.StateFinished, printer.StateFailed:
			idleTicks++
			st.NozzleTemp, st.BedTemp, st.NozzleTarget, st.BedTarget = 28, 30, 0, 0
			if idleTicks >= 5 {
				idleTicks, printTicks = 0, 0
				job++
				st.State = printer.StatePrinting
				st.Job = fmt.Sprintf("demo_part_%03d", job)
				st.Progress, st.Layer, st.TotalLayers = 0, 0, 100
				st.RemainingMin = 100 * percentStep / 60
				for i := range st.Trays {
					st.Trays[i].Active = i == job%len(st.Trays)
				}
			}
		case printer.StatePrinting:
			printTicks++
			st.Progress = printTicks / percentStep
			st.Layer = st.Progress
			st.RemainingMin = ((100*percentStep - printTicks) + 59) / 60
			st.NozzleTemp, st.NozzleTarget = 219+rand.Float64()*2, 220
			st.BedTemp, st.BedTarget = 54+rand.Float64()*2, 55
			if st.Progress >= 100 {
				st.State = printer.StateFinished
				st.RemainingMin = 0
				for i := range st.Trays {
					if st.Trays[i].Active && st.Trays[i].RemainPct > 5 {
						st.Trays[i].RemainPct -= 5
					}
				}
			}
		}
		d.mu.Unlock()
	}
}

func (d *Driver) publish() {
	d.mu.Lock()
	st := d.st
	st.UpdatedAt = time.Now()
	if len(st.Extruders) > 0 {
		st.Extruders = append([]printer.Extruder(nil), st.Extruders...)
		st.Extruders[0].Temp, st.Extruders[0].Target = st.NozzleTemp, st.NozzleTarget
	}
	st.Trays = append([]printer.Tray(nil), st.Trays...)
	st.Errors = append([]printer.HMSError{}, st.Errors...)
	st.ErrorsKnown = true
	st.AMS = append([]printer.AMSUnit(nil), st.AMS...)
	sink := d.sink
	d.mu.Unlock()
	if sink != nil {
		sink.UpdateStatus(st)
	}
}

// Command implements printer.Commander.
func (d *Driver) Command(_ context.Context, a printer.Action) error {
	d.mu.Lock()
	st := &d.st
	var err error
	switch a {
	case printer.ActionPause:
		if st.State != printer.StatePrinting {
			err = &printer.RejectedError{Reason: "not printing"}
		} else {
			st.State = printer.StatePaused
		}
	case printer.ActionResume:
		if st.State != printer.StatePaused {
			err = &printer.RejectedError{Reason: "not paused"}
		} else {
			st.State = printer.StatePrinting
		}
	case printer.ActionStop:
		if st.State != printer.StatePrinting && st.State != printer.StatePaused {
			err = &printer.RejectedError{Reason: "nothing to stop"}
		} else {
			st.State = printer.StateFailed
		}
	case printer.ActionLightOn:
		st.Light = "on"
	case printer.ActionLightOff:
		st.Light = "off"
	case printer.ActionRecordOn:
		st.Recording = "on"
	case printer.ActionRecordOff:
		st.Recording = "off"
	default:
		err = printer.ErrUnsupported
	}
	d.mu.Unlock()
	if err == nil {
		d.publish()
	}
	return err
}
