package bambu

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Upload implements printer.Launcher: the file goes to the root of the printer
// storage over FTPS.
func (d *Driver) Upload(ctx context.Context, name string, r io.Reader, size int64, progress func(int64)) (string, error) {
	if strings.ContainsAny(name, "/\\") || name == "" {
		return "", fmt.Errorf("bad file name %q", name)
	}
	c, err := d.ftpDial(ctx)
	if err != nil {
		return "", err
	}
	defer d.ftpClose(c)
	p := "/" + name
	cr := &printer.CountingReader{R: &ctxReader{ctx: ctx, r: r}, Progress: progress}
	if err := c.Stor(p, cr); err != nil {
		return "", fmt.Errorf("upload to the printer: %w", err)
	}
	if size > 0 && cr.N != size {
		return "", fmt.Errorf("upload to the printer: sent %d of %d bytes", cr.N, size)
	}
	d.log.Info("file uploaded", "path", p, "bytes", cr.N)
	return p, nil
}

// legacyTray is the single-number slot id of the old ams_mapping list:
// unit*4+slot for AMS units 0-3, 16+n for AMS HT units 128+n.
func legacyTray(t *printer.TrayRef) int {
	switch {
	case t == nil:
		return -1
	case t.Unit < 0:
		return -1 // external spools are -1 in the legacy list (BambuStudio does the same)
	case t.Unit >= 128 && t.Unit < 136:
		return 16 + t.Unit - 128
	default:
		return t.Unit*4 + t.Slot
	}
}

// StartPrint implements printer.Launcher with the "project_file" command.
// Filaments go both as the old ams_mapping list and the newer ams_mapping2
// list of {ams_id, slot_id}; external spools use their own id (255 / 254).
func (d *Driver) StartPrint(ctx context.Context, req printer.StartRequest) error {
	d.mu.Lock()
	online, serial := d.online, d.serial
	d.mu.Unlock()
	if !online || serial == "" {
		return printer.ErrOffline
	}
	plate := req.Plate
	if plate <= 0 {
		plate = 1
	}
	mapping := make([]int, len(req.Filaments))
	mapping2 := make([]map[string]int, len(req.Filaments))
	useAMS := false
	for i, t := range req.Filaments {
		mapping[i] = legacyTray(t)
		switch {
		case t == nil:
			mapping2[i] = map[string]int{"ams_id": 255, "slot_id": 255}
		case t.Unit < 0:
			id := t.ExtID
			if id == 0 {
				id = extIDMain
			}
			mapping2[i] = map[string]int{"ams_id": id, "slot_id": 0}
		default:
			useAMS = true
			mapping2[i] = map[string]int{"ams_id": t.Unit, "slot_id": t.Slot}
		}
	}
	if len(mapping) == 0 {
		mapping = []int{-1}
		mapping2 = []map[string]int{{"ams_id": 255, "slot_id": 255}}
	}
	file := strings.TrimPrefix(path.Clean("/"+req.Path), "/")
	// With a plate type the printer compares it with the plate it reads and
	// stops with "wrong plate" (0500_8051); "auto" skips that check.
	bed := req.BedType
	if bed == "" {
		bed = "auto"
	}
	cmd := map[string]any{
		"command":        "project_file",
		"param":          fmt.Sprintf("Metadata/plate_%d.gcode", plate),
		"url":            "ftp://" + file,
		"file":           file,
		"subtask_name":   req.Name,
		"bed_type":       bed,
		"timelapse":      req.Timelapse,
		"bed_leveling":   req.BedLeveling,
		"bed_levelling":  req.BedLeveling,
		"flow_cali":      true,
		"vibration_cali": true,
		"layer_inspect":  false,
		"use_ams":        useAMS,
		"ams_mapping":    mapping,
		"ams_mapping2":   mapping2,
		"profile_id":     "0",
		"project_id":     "0",
		"subtask_id":     "0",
		"task_id":        "0",
	}
	return d.sendAndWait(ctx, serial, map[string]any{"print": cmd})
}
