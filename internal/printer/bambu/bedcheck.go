package bambu

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Printers that look for objects on their bed with the chamber camera, as at
// the start of a print ("Heatbed surface foreign object detection").
var seesBed = map[string]bool{"Bambu Lab H2S": true, "Bambu Lab H2D": true}

// bedCheckTimeout: the answer comes about 30 s after the command; the printer
// takes more pictures when it is not sure.
const bedCheckTimeout = 80 * time.Second

// bedVerdict is the last step of the printer's own check, which it reports as
// a command it runs: I1 = something is on the bed, I0 = nothing. Seen in 23
// checks before prints and in tries with an empty bed (I0) and with a part on
// it (I1). Outside a print the printer raises no error for what it finds.
var bedVerdict = regexp.MustCompile(`M972 S(?:26|36) P1 C\d+ I([01])\b`)

// readBedVerdict finds the end of a bed check in a report.
func readBedVerdict(delta map[string]any) (found, ok bool) {
	p := getMap(delta, "print")
	if cmd, _ := getStr(p, "command"); cmd != "gcode_line" {
		return false, false
	}
	param, _ := getStr(p, "param")
	m := bedVerdict.FindStringSubmatch(param)
	if m == nil {
		return false, false
	}
	return m[1] == "1", true
}

// CheckBed implements printer.BedChecker. The head homes in X and parks and
// the bed goes down 2 cm; when the printer is not sure it also raises the bed
// some centimetres for more pictures. There is no homing in Z, which would
// press whatever lies on the bed against the nozzle.
func (d *Driver) CheckBed(ctx context.Context, textured bool) (bool, error) {
	d.mu.Lock()
	online := d.online && d.client != nil
	serial := d.serial
	st := d.buildLocked()
	d.mu.Unlock()
	if !online {
		return false, printer.ErrOffline
	}
	if !st.SeesBed {
		return false, printer.ErrUnsupported
	}
	if st.Busy() {
		return false, &printer.RejectedError{Reason: "the printer is busy"}
	}
	look := "M972 S36 P0 C0 X1\n"
	if textured {
		look = "M972 S26 P0 C0\n"
	}
	verdict := make(chan bool, 1)
	d.mu.Lock()
	d.bedVerdict = verdict
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.bedVerdict == verdict {
			d.bedVerdict = nil
		}
		d.mu.Unlock()
	}()
	msg := map[string]any{"print": map[string]any{"command": "gcode_line",
		"param": "G28 X T300\nG150.3 F18000\nM400 P200\n" + look + "M400\n"}}
	if err := d.sendAndWait(ctx, serial, msg); err != nil && !errors.Is(err, printer.ErrNoAck) {
		return false, err
	}
	select {
	case found := <-verdict:
		return found, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(bedCheckTimeout):
		return false, errors.New("the printer did not say what it sees")
	}
}
