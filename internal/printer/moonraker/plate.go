package moonraker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// plateViewZ is where the bed stands so that the chamber camera of a K2 Plus
// sees the whole plate in good light (Z grows downwards: 0 is at the nozzle).
// Chosen from pictures at Z 5, 60 and 120 on 2026-12-04.
const plateViewZ = 120

// PresentPlate implements printer.PlatePresenter: home when the axes are not
// homed, then move the bed into the camera's view.
func (d *Driver) PresentPlate(ctx context.Context) error {
	d.mu.Lock()
	online, host := d.online, d.host
	st := d.buildLocked()
	d.mu.Unlock()
	if !online {
		return printer.ErrOffline
	}
	switch st.State {
	case printer.StatePrinting, printer.StatePreparing, printer.StatePaused, printer.StateCalibrating:
		return &printer.RejectedError{Reason: "the printer is busy"}
	}
	var q struct {
		Result struct {
			Status struct {
				Toolhead struct {
					HomedAxes string `json:"homed_axes"`
				} `json:"toolhead"`
			} `json:"status"`
		} `json:"result"`
	}
	if err := d.getJSON(ctx, host, "/printer/objects/query?toolhead=homed_axes", &q); err != nil {
		return err
	}
	script := fmt.Sprintf("G90\nG1 Z%d F1200\nM400", plateViewZ)
	if q.Result.Status.Toolhead.HomedAxes != "xyz" {
		script = "G28\n" + script
	}
	return d.gcode(ctx, host, script, 3*time.Minute)
}

// gcode runs a G-code script and waits until the printer has done it.
func (d *Driver) gcode(ctx context.Context, host, script string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u := fmt.Sprintf("http://%s:%d/printer/gcode/script?script=%s", host, defaultPort, url.QueryEscape(script))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{}).Do(req) // homing takes longer than the usual request timeout
	if err != nil {
		return fmt.Errorf("G-code to the printer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error.Message == "" {
			e.Error.Message = resp.Status
		}
		return &printer.RejectedError{Reason: e.Error.Message}
	}
	d.log.Info("plate shown to the camera", "z", plateViewZ)
	return nil
}
