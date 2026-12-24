package mock

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
)

// A simulated printer with a model (Config.Model, e.g. "Bambu Lab H2S") acts
// like that printer for the farm: it reports the model, its nozzles and AMS
// slots, waits idle until the farm sends a print, prints it for as long as the
// slicer estimated and then waits with the part on the bed. Slots can be set
// like on a real printer. The environment variable FARM_MOCK_SPEED speeds the
// prints up (e.g. 60: a one hour print takes a minute); FARM_MOCK_PROGRESS=random
// starts every print somewhere between 10 and 80 percent (screenshots).

// modelSetup fills the status of a printer of the given model.
func modelSetup(st *printer.Status, model string) {
	st.ProductName = model
	// The farm treats it as a printer of that brand (file format, AMS rules).
	switch {
	case strings.HasPrefix(model, "Bambu Lab"):
		st.Brand = "bambu"
	case strings.HasPrefix(model, "Creality"):
		st.Brand = "klipper"
	}
	nozzle := printer.Extruder{NozzleDiameter: 0.4, NozzleType: "hardened_steel"}
	units := 1
	amsName := "AMS 2 Pro"
	switch {
	case strings.Contains(model, "H2D"):
		r, l := nozzle, nozzle
		r.ID, r.Label, l.ID, l.Label = 0, "R", 1, "L"
		st.Extruders = []printer.Extruder{r, l}
		units = 2
	case strings.Contains(model, "A1"), strings.Contains(model, "A2"):
		nozzle.NozzleType = "stainless_steel"
		amsName = "AMS Lite"
		st.Extruders = []printer.Extruder{nozzle}
	case strings.Contains(model, "Creality"), strings.Contains(model, "K2"):
		amsName = "CFS"
		st.Extruders = []printer.Extruder{nozzle}
	default:
		st.Extruders = []printer.Extruder{nozzle}
	}
	st.AMS = nil
	st.Trays = nil
	colors := []string{"FFFFFF", "161616", "E53935", "1E88E5", "F5C518", "43A047", "FF7A00", "8E24AA"}
	for u := 0; u < units; u++ {
		st.AMS = append(st.AMS, printer.AMSUnit{ID: u, Name: amsName, Extruder: u, Humidity: 15 + rand.IntN(10)})
		for s := 0; s < 4; s++ {
			t := printer.Tray{Unit: u, Slot: s, Extruder: u, Type: "PLA",
				Color: colors[(u*4+s)%len(colors)], RemainPct: 40 + rand.IntN(60), RemainG: -1}
			if s == 0 && st.Brand == "bambu" { // a spool with a chip
				t.RFID, t.Brand, t.WeightG = true, "PLA Basic", 1000
				t.RemainG = t.RemainPct * 10
				t.SpoolUUID = fmt.Sprintf("%X", md5.Sum([]byte(fmt.Sprintf("%s-%d-%d", st.ID, u, s))))
			}
			st.Trays = append(st.Trays, t)
		}
	}
	st.Light = "off"
	st.Recording = "off"
}

// speed is how much faster than real time prints run.
func speed() float64 {
	if f, err := strconv.ParseFloat(os.Getenv("FARM_MOCK_SPEED"), 64); err == nil && f > 0 {
		return f
	}
	return 1
}

// modelTick moves a print of a model printer on; called with d.mu held.
func (d *Driver) modelTick() {
	st := &d.st
	switch st.State {
	case printer.StatePrinting:
		elapsed := time.Since(d.started).Seconds() * speed()
		total := math.Max(float64(d.printS), 60)
		frac := math.Min(elapsed/total, 1)
		st.Progress = int(frac * 100)
		st.Layer = int(frac * float64(st.TotalLayers))
		st.RemainingMin = int(math.Ceil((total - elapsed) / speed() / 60))
		st.NozzleTemp, st.NozzleTarget = 219+rand.Float64()*2, 220
		st.BedTemp, st.BedTarget = 54+rand.Float64()*2, 55
		st.PrintTimeS = int(elapsed)
		if frac >= 1 {
			st.State = printer.StateFinished
			st.Progress, st.RemainingMin = 100, 0
			for i := range st.Trays {
				if st.Trays[i].Active {
					st.Trays[i].Active = false
					st.Trays[i].RemainPct = max(st.Trays[i].RemainPct-3, 1)
					if st.Trays[i].RFID {
						st.Trays[i].RemainG = st.Trays[i].RemainPct * 10
					}
				}
			}
		}
	case printer.StatePaused:
		d.started = d.started.Add(time.Second) // a pause does not count
	default:
		st.NozzleTemp, st.BedTemp, st.NozzleTarget, st.BedTarget = 28, 30, 0, 0
	}
}

// Upload implements printer.Launcher: the file is read for its print time and
// layers, then forgotten.
func (d *Driver) Upload(_ context.Context, name string, r io.Reader, _ int64, progress func(int64)) (string, error) {
	if d.cfg.Model == "" {
		return "", printer.ErrUnsupported
	}
	dir, err := os.MkdirTemp("", "farm-mock-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, filepath.Base(name))
	f, err := os.Create(file)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, r)
	f.Close()
	if err != nil {
		return "", err
	}
	if progress != nil {
		progress(n)
	}
	meta, _ := projects.Read(file)
	d.mu.Lock()
	d.files["/"+name] = meta
	d.mu.Unlock()
	return "/" + name, nil
}

// StartPrint implements printer.Launcher.
func (d *Driver) StartPrint(_ context.Context, req printer.StartRequest) error {
	d.mu.Lock()
	meta, ok := d.files[req.Path]
	st := &d.st
	var err error
	switch {
	case d.cfg.Model == "":
		err = printer.ErrUnsupported
	case !ok:
		err = &printer.RejectedError{Reason: "file not found: " + req.Path}
	case st.State == printer.StatePrinting || st.State == printer.StatePaused:
		err = &printer.RejectedError{Reason: "already printing"}
	}
	if err != nil {
		d.mu.Unlock()
		return err
	}
	d.printS = meta.TimeS
	for _, p := range meta.Plates {
		if p.Index == req.Plate && p.TimeS > 0 {
			d.printS = p.TimeS
		}
	}
	if d.printS == 0 {
		d.printS = 3600
	}
	d.started = time.Now()
	if os.Getenv("FARM_MOCK_PROGRESS") == "random" {
		ahead := (0.1 + 0.7*rand.Float64()) * float64(d.printS) / speed()
		d.started = d.started.Add(-time.Duration(ahead * float64(time.Second)))
	}
	st.State = printer.StatePrinting
	st.Job = strings.TrimSuffix(strings.TrimSuffix(req.Name, ".gcode.3mf"), ".gcode")
	st.File = req.Path
	st.Progress, st.Layer = 0, 0
	st.TotalLayers = max(int(float64(d.printS)/30), 20)
	st.RemainingMin = d.printS / 60
	for i := range st.Trays {
		st.Trays[i].Active = false
	}
	for _, ref := range req.Filaments {
		if ref == nil {
			continue
		}
		for i := range st.Trays {
			if st.Trays[i].Unit == ref.Unit && st.Trays[i].Slot == ref.Slot {
				st.Trays[i].Active = true
				break
			}
		}
	}
	d.mu.Unlock()
	d.publish()
	return nil
}

// SetSlot implements printer.SlotSetter.
func (d *Driver) SetSlot(_ context.Context, s printer.SlotSetting) error {
	d.mu.Lock()
	found := false
	for i := range d.st.Trays {
		t := &d.st.Trays[i]
		if t.Unit == s.Unit && t.Slot == s.Slot {
			if t.SpoolUUID != "" {
				if d.chips == nil {
					d.chips = map[[2]int]printer.Tray{}
				}
				d.chips[[2]int{s.Unit, s.Slot}] = *t
				*t = printer.Tray{Unit: t.Unit, Slot: t.Slot, Extruder: t.Extruder, Active: t.Active, RemainPct: -1, RemainG: -1}
			}
			t.Type, t.Color, t.ProfileID, t.Empty = s.Type, strings.ToUpper(s.Color), s.ProfileID, false
			t.NozzleMin, t.NozzleMax = s.NozzleMin, s.NozzleMax
			found = true
		}
	}
	d.mu.Unlock()
	if !found {
		return &printer.RejectedError{Reason: "no such slot"}
	}
	d.publish()
	return nil
}

// ReadChip implements printer.ChipReader: the slot is "reading" for a few
// seconds and holds the same spool after it.
func (d *Driver) ReadChip(_ context.Context, unit, slot int) error {
	if !d.setReading(unit, slot, true) {
		return &printer.RejectedError{Reason: "no such slot"}
	}
	time.AfterFunc(4*time.Second, func() { d.setReading(unit, slot, false) })
	return nil
}

// ReadsAtStart implements printer.ChipReader.
func (d *Driver) ReadsAtStart(int) bool { return false }

func (d *Driver) setReading(unit, slot int, on bool) bool {
	d.mu.Lock()
	found := false
	for i := range d.st.Trays {
		if t := &d.st.Trays[i]; t.Unit == unit && t.Slot == slot {
			if old, ok := d.chips[[2]int{unit, slot}]; ok && !on {
				old.Active = t.Active
				*t = old
				delete(d.chips, [2]int{unit, slot})
			}
			t.Reading, found = on, true
		}
	}
	d.mu.Unlock()
	if found {
		d.publish()
	}
	return found
}
