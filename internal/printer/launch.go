package printer

import (
	"context"
	"io"
)

// TrayRef names one filament slot of a printer (see Tray).
type TrayRef struct {
	Unit  int `json:"unit"` // AMS unit id, -1 for an external spool
	Slot  int `json:"slot"`
	ExtID int `json:"ext_id,omitempty"` // external spool: the printer's own id
}

// StartRequest starts a print of a file already on the printer's storage.
type StartRequest struct {
	Path  string // file on the printer storage, e.g. "/P0001_cat.gcode.3mf"
	Name  string // job name shown on the printer
	Plate int    // plate of a .gcode.3mf (1-based); 0 for plain G-code
	// Filaments maps each filament of the file (index = filament number - 1)
	// to the slot that feeds it; nil entries are filaments the plate does not use.
	Filaments   []*TrayRef
	BedLeveling bool
	Timelapse   bool // record a timelapse (Bambu); the server collects it after the print
	// BedType is the build plate the file is sliced for, as the printer names
	// it (Bambu: "textured_plate"); "" lets the printer decide ("auto").
	BedType string
}

// Launcher is implemented by drivers that can receive a file and start printing it.
type Launcher interface {
	// Upload stores a file in the root of the printer storage and returns its path.
	// progress (may be nil) gets the bytes sent so far.
	Upload(ctx context.Context, name string, r io.Reader, size int64, progress func(int64)) (string, error)
	// StartPrint starts printing an uploaded file.
	StartPrint(ctx context.Context, req StartRequest) error
}

// CountingReader reports read progress.
type CountingReader struct {
	R        io.Reader
	N        int64
	Progress func(int64)
}

func (c *CountingReader) Read(p []byte) (int, error) {
	n, err := c.R.Read(p)
	c.N += int64(n)
	if c.Progress != nil && n > 0 {
		c.Progress(c.N)
	}
	return n, err
}
