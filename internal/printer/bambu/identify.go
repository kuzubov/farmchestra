package bambu

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

const (
	identifyBlinks = 3
	identifyPause  = 700 * time.Millisecond
	// The bed is moved this far and back on printers without a light.
	identifyMoveMM = 20
)

// hasChamberLight reports whether the model has a light the farm can switch.
// A series printers (A1, A1 mini, A2L) report a chamber_light node but have no light.
func hasChamberLight(product string) bool {
	return !strings.HasPrefix(product, "Bambu Lab A")
}

// hasChamber reports whether the model is enclosed. A series printers are open
// frame; they still report chamber_temper (a fixed 5 on the A2L), which is not a
// measurement and is dropped.
func hasChamber(product string) bool {
	return !strings.HasPrefix(product, "Bambu Lab A")
}

// Identify implements printer.Identifier: blink the chamber light a few times and
// leave it as it was, or, on printers without a light, move the bed forward and back.
func (d *Driver) Identify(ctx context.Context) (string, error) {
	d.mu.Lock()
	online := d.online && d.client != nil
	st := d.buildLocked()
	d.mu.Unlock()
	if !online {
		return "", printer.ErrOffline
	}
	if hasChamberLight(st.ProductName) {
		return "light", d.blink(ctx, st.Light == "on")
	}
	switch st.State {
	case printer.StatePrinting, printer.StatePreparing, printer.StatePaused:
		return "", &printer.RejectedError{Reason: "the printer is busy, the bed is not moved during a print"}
	}
	return "bed", d.moveBed(ctx)
}

func (d *Driver) blink(ctx context.Context, wasOn bool) error {
	first, second := printer.ActionLightOff, printer.ActionLightOn
	if !wasOn {
		first, second = printer.ActionLightOn, printer.ActionLightOff
	}
	for i := 0; i < identifyBlinks; i++ {
		for _, a := range []printer.Action{first, second} {
			if err := d.Command(ctx, a); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(identifyPause):
			}
		}
	}
	return nil
}

// moveBed jogs the Y axis (the bed on bed-slinger printers) the same way the
// slicer's manual controls do: relative move inside the soft limits, then back.
func (d *Driver) moveBed(ctx context.Context) error {
	d.mu.Lock()
	serial := d.serial
	d.mu.Unlock()
	jog := func(mm int) string {
		return "M211 S \nM211 X1 Y1 Z1\nM1002 push_ref_mode\nG91 \nG1 Y" + strconv.Itoa(mm) + ".0 F3000\nM1002 pop_ref_mode\nM211 R\n"
	}
	for _, mm := range []int{identifyMoveMM, -identifyMoveMM} {
		msg := map[string]any{"print": map[string]any{"command": "gcode_line", "param": jog(mm)}}
		// Not every firmware answers gcode_line; a missing reply is not a failure.
		if err := d.sendAndWait(ctx, serial, msg); err != nil && !errors.Is(err, printer.ErrNoAck) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return nil
}

// ReadPlate implements printer.PlateReader: the printer reads the marker of its
// build plate with the toolhead camera, as at the start of a print, and
// reports the plate code (device.plate.cur_id). An unhomed printer is homed
// first (home), which takes about a minute.
func (d *Driver) ReadPlate(ctx context.Context, home bool) error {
	d.mu.Lock()
	online := d.online && d.client != nil
	serial := d.serial
	st := d.buildLocked()
	d.mu.Unlock()
	if !online {
		return printer.ErrOffline
	}
	if !st.ReadsPlate {
		return &printer.RejectedError{Reason: "this printer does not read the plate type"}
	}
	switch st.State {
	case printer.StatePrinting, printer.StatePreparing, printer.StatePaused, printer.StateCalibrating:
		return &printer.RejectedError{Reason: "the printer is busy"}
	}
	gcode := "M972 S19 P0 C0\n" // heatbed presence detection: reads the plate marker
	if home {
		gcode = "G28\n" + gcode
	}
	msg := map[string]any{"print": map[string]any{"command": "gcode_line", "param": gcode}}
	if err := d.sendAndWait(ctx, serial, msg); err != nil && !errors.Is(err, printer.ErrNoAck) {
		return err
	}
	return nil
}
