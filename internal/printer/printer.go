// Package printer defines the brand-agnostic printer model shared by all drivers.
package printer

import (
	"context"
	"time"
)

// State is the normalized printer state, independent of brand and firmware.
type State string

const (
	StateUnknown   State = "unknown"
	StateOffline   State = "offline"
	StateIdle      State = "idle"
	StatePreparing State = "preparing"
	StatePrinting  State = "printing"
	StatePaused    State = "paused"
	StateFinished  State = "finished"
	StateFailed    State = "failed"
	// StateCalibrating: the printer runs its own calibration (not a print job).
	StateCalibrating State = "calibrating"
)

// Config describes how to reach one printer. Only Host (and AccessCode for Bambu)
// is required; everything else is read from the printer or assigned by the server.
type Config struct {
	// ID is the internal, never changing key. Assigned by the server when empty.
	ID string `yaml:"id" json:"id"`
	// Label is the short human-readable printer number used on stickers and in
	// instructions ("go to printer 17"). Free text such as "R2-3-04" (rack, shelf,
	// place) is allowed. Auto-numbered when empty; can change when a printer moves.
	Label      string `yaml:"label" json:"label"`
	Name       string `yaml:"name" json:"name"`
	Brand      string `yaml:"brand" json:"brand"`
	Model      string `yaml:"model" json:"model"`
	Host       string `yaml:"host" json:"host"`
	Serial     string `yaml:"serial" json:"serial"`
	AccessCode string `yaml:"access_code" json:"-"`
}

// Tray is one filament slot: an AMS slot or an external spool holder.
type Tray struct {
	Unit     int  `json:"unit"`     // AMS unit id as reported by the printer, -1 for external spool
	Slot     int  `json:"slot"`     // slot within the unit (external spools: index of the holder)
	Extruder int  `json:"extruder"` // extruder this tray feeds, -1 when unknown
	Empty    bool `json:"empty"`
	// Unidentified: the printer senses filament in the slot but does not know
	// what it is (Bambu shows "?"): no type, colour or tag.
	Unidentified bool `json:"unidentified,omitempty"`
	// Unverified: a spool without a tag was put in while the farm watched and
	// nobody has said what it is since. The printer may show the slot's old
	// description (an AMS keeps it), so type and colour are not to be trusted.
	Unverified bool `json:"unverified,omitempty"`
	// Reading: the AMS is still taking in a spool just put in (reading its tag).
	Reading   bool   `json:"reading,omitempty"`
	Type      string `json:"type,omitempty"`  // PLA, PETG, ...
	Brand     string `json:"brand,omitempty"` // sub brand / product name
	Color     string `json:"color,omitempty"` // RRGGBB hex, RRGGBB80 when see-through
	RemainPct int    `json:"remain_pct"`      // -1 when unknown
	RFID      bool   `json:"rfid"`            // spool identified by RFID tag
	Active    bool   `json:"active"`          // currently feeding
	// ExtID is the printer's own id of an external spool holder (Bambu: 255 / 254).
	ExtID int `json:"ext_id,omitempty"`
	// Linked is the group of spools the printer itself switches between when
	// one runs out (Bambu AMS filament backup, Creality CFS auto refill):
	// 1, 2, ... for each group of two or more slots, as the printer reports
	// it; 0 = not linked.
	Linked int `json:"linked,omitempty"`

	ProfileID string   `json:"profile_id,omitempty"` // slicer filament profile, e.g. GFA01 (Bambu PLA Matte)
	ProductID string   `json:"product_id,omitempty"` // Bambu product/color code from the tag, e.g. A01-R1
	Colors    []string `json:"colors,omitempty"`     // all colors of multi-color filament, RRGGBB
	SpoolUUID string   `json:"spool_uuid,omitempty"` // unique id of an RFID spool
	TagUID    string   `json:"tag_uid,omitempty"`
	WeightG   int      `json:"weight_g,omitempty"` // nominal net filament weight
	RemainG   int      `json:"remain_g"`           // estimated grams left, -1 when unknown
	LengthM   int      `json:"length_m,omitempty"` // nominal filament length
	Diameter  float64  `json:"diameter,omitempty"` // mm
	NozzleMin int      `json:"nozzle_min,omitempty"`
	NozzleMax int      `json:"nozzle_max,omitempty"`

	// Spool is what the farm itself knows of the spool in the slot; nil for a
	// spool without a chip that nobody named. Set by the farm, not the driver.
	Spool *SlotSpool `json:"spool,omitempty"`
}

// SlotSpool is the farm's own count of the spool in a slot (package spools).
type SlotSpool struct {
	UUID string `json:"uuid"` // "" = no chip
	// LeftG is what is left by the farm's count, nil while not known.
	LeftG *int `json:"left_g,omitempty"`
	// Guess: counted as new, but an AMS measured much less on it at first.
	Guess bool `json:"guess,omitempty"`
	// Picked: a person said which spool it is; the printer did not read it.
	Picked bool `json:"picked,omitempty"`
	// Empty: it ran out before, and is in a slot again.
	Empty bool `json:"empty,omitempty"`
	// Told: the printer was told something else (leftovers mode); these are
	// what is really in the slot (Color "": a leftover of any colour).
	Told  bool   `json:"told,omitempty"`
	Type  string `json:"type,omitempty"`
	Color string `json:"color,omitempty"`
	Name  string `json:"name,omitempty"`
}

// AMSUnit is one automatic material system attached to the printer.
type AMSUnit struct {
	ID       int     `json:"id"`
	Name     string  `json:"name,omitempty"` // e.g. "AMS 2 Pro", "AMS Lite"
	Serial   string  `json:"serial,omitempty"`
	Firmware string  `json:"firmware,omitempty"`
	Extruder int     `json:"extruder"` // extruder it feeds, -1 when unknown
	Humidity int     `json:"humidity"` // percent when known, otherwise the printer's level index; -1 unknown
	Temp     float64 `json:"temp"`
}

// Extruder is one print head / nozzle.
type Extruder struct {
	ID             int     `json:"id"`
	Label          string  `json:"label,omitempty"` // "R"/"L" on dual-nozzle printers
	Temp           float64 `json:"temp"`
	Target         float64 `json:"target"`
	NozzleDiameter float64 `json:"nozzle_diameter,omitempty"`
	NozzleType     string  `json:"nozzle_type,omitempty"`
}

// HMSError is a health-management error reported by the printer.
type HMSError struct {
	Code string `json:"code"` // e.g. 0300_0100_0001_0007
	// Filled by the hub from the code catalog and the farm's rules:
	Text  string `json:"text,omitempty"`  // human-readable description, "" when unknown
	Level string `json:"level,omitempty"` // critical, warning, info, ignore
	URL   string `json:"url,omitempty"`   // vendor wiki article
	Note  string `json:"note,omitempty"`  // farm note from the rule for this code
	// Checked: a person looked at the printer after this error and found it fit.
	Checked bool `json:"checked,omitempty"`
	// Own is the level given by the driver, for codes that are in no catalog.
	Own string `json:"-"`
}

// Runout is a spool that ran out during the running print, as reported by a
// printer that names the slot (Creality CFS).
type Runout struct {
	Unit  int       `json:"unit"`
	Slot  int       `json:"slot"`
	Type  string    `json:"type,omitempty"` // what the slot held
	Color string    `json:"color,omitempty"`
	At    time.Time `json:"at"`
	// Stopped: the printer stopped the print for it. Before that the print goes
	// on with the filament left in the tube.
	Stopped bool `json:"stopped"`
	// Backup: another slot holds the same filament, the printer goes on from it.
	Backup bool `json:"backup,omitempty"`
	// Faults counts the errors the printer sent since the spool ran out.
	Faults int `json:"-"`
}

// Status is a full snapshot of one printer.
type Status struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Name   string `json:"name"`
	Brand  string `json:"brand"`
	Model  string `json:"model"`
	Host   string `json:"host"`
	Serial string `json:"serial,omitempty"`
	MAC    string `json:"mac,omitempty"`

	ProductName string `json:"product_name,omitempty"` // as reported by the printer, e.g. "Bambu Lab H2D"
	Firmware    string `json:"firmware,omitempty"`

	Online   bool   `json:"online"`
	State    State  `json:"state"`
	RawState string `json:"raw_state,omitempty"`

	Job string `json:"job,omitempty"`
	// File is the printed file as the printer names it (path on its storage when known).
	File     string `json:"file,omitempty"`
	Progress int    `json:"progress"`
	// Smooth fractional progress estimated by the server (see package progress) and
	// its rate in percent per second, so clients can keep it moving between updates.
	ProgressExact float64 `json:"progress_exact"`
	ProgressRate  float64 `json:"progress_rate"`
	// ProgressNative is set by drivers whose printer reports fractional progress
	// itself; the server estimator is then not used.
	ProgressNative bool `json:"-"`
	// ErrorsKnown is set when Errors comes from a full error list of the printer.
	// A report without the list (partial update right after connecting) must not
	// be read as "all errors cleared".
	ErrorsKnown  bool `json:"-"`
	Layer        int  `json:"layer"`
	TotalLayers  int  `json:"total_layers"`
	RemainingMin int  `json:"remaining_min"`
	// What the printer itself counts for the current or last print (Klipper):
	// print time in seconds and filament fed in mm; 0 when not reported.
	PrintTimeS     int     `json:"-"`
	FilamentUsedMM float64 `json:"-"`
	// ElapsedS is how long ago the print began, pauses included (Klipper); 0
	// when not reported.
	ElapsedS int `json:"-"`
	// PrintPlate is the plate of the print file being printed (0 = not known)
	// and PrintSlots the slot each filament of it is fed from (index = number
	// in the file - 1, nil = not used or not known), as the printer tells them.
	PrintPlate int        `json:"-"`
	PrintSlots []*TrayRef `json:"-"`

	NozzleTemp   float64 `json:"nozzle_temp"`
	NozzleTarget float64 `json:"nozzle_target"`
	BedTemp      float64 `json:"bed_temp"`
	BedTarget    float64 `json:"bed_target"`
	ChamberTemp  float64 `json:"chamber_temp"`

	Extruders  []Extruder `json:"extruders"`
	AMS        []AMSUnit  `json:"ams"`
	Trays      []Tray     `json:"trays"`
	Errors     []HMSError `json:"errors"`
	PrintError string     `json:"print_error,omitempty"` // hex code, empty when none
	// Filled by the hub for PrintError:
	PrintErrorText  string `json:"print_error_text,omitempty"`
	PrintErrorLevel string `json:"print_error_level,omitempty"`
	WiFi            string `json:"wifi,omitempty"`
	// StorageState: "ok", "none" (no card/drive), "abnormal", "readonly", "" when unknown.
	StorageState string `json:"storage_state,omitempty"`
	// Storage is the last storage scan, filled by the server, nil before the first scan.
	Storage *StorageUsage `json:"storage,omitempty"`
	// StorageTask is the running or last long storage operation, filled by the server.
	StorageTask *StorageTask `json:"storage_task,omitempty"`
	// Recording is the printer's continuous camera recording: "on", "off", "" = not supported/unknown.
	Recording string `json:"recording,omitempty"`
	// RecordingMode is the farm policy, filled by the server: off (default), once, always.
	RecordingMode string `json:"recording_mode,omitempty"`
	// Stage is what the printer is doing right now when it says so
	// ("Auto bed leveling", "Calibrating motor noise"); "" otherwise.
	Stage string `json:"stage,omitempty"`
	// Resuming: still paused by its own word, but already on its way back to
	// printing (a Creality K2 heats, feeds and purges for about 2 minutes).
	Resuming bool `json:"resuming,omitempty"`
	// Runout is a spool that ran out during this print, nil when none.
	Runout *Runout `json:"runout,omitempty"`
	// BedJob, filled by the server, is the print still on the bed: set when a
	// print ends, cleared when the user confirms the bed is clear. The printer
	// takes no new print from the farm until then.
	BedJob *BedJob `json:"bed_job,omitempty"`
	// JobPlate, filled by the server, is the plate of the slicer project the
	// running print is (nil = not known, e.g. started at the printer).
	JobPlate *JobPlate `json:"job_plate,omitempty"`
	// TransferRate is the measured download speed from this printer's storage (bytes/s), 0 = unknown.
	TransferRate int64 `json:"transfer_rate,omitempty"`
	// Light is the chamber light state: "on", "off" or "" when the printer has none / unknown.
	Light string `json:"light,omitempty"`
	// PlateCode is the build plate code the printer last read from the plate's
	// marker (Bambu H2: "P0101"); "" when it has not read one since it started.
	PlateCode string `json:"plate_code,omitempty"`
	// ReadsPlate is true for printers that read the plate marker (and can be
	// asked to, see PlateReader).
	ReadsPlate bool `json:"reads_plate,omitempty"`
	// SeesBed is true for printers that can look whether something lies on
	// their bed (see BedChecker).
	SeesBed bool `json:"sees_bed,omitempty"`
	// CameraPlate is true for printers whose plate the farm checks with the
	// chamber camera after moving the bed into view (see PlatePresenter).
	CameraPlate bool `json:"camera_plate,omitempty"`
	// Homed is true when the printer knows the position of every axis.
	Homed bool `json:"-"`
	// Plate, filled by the server, is the build plate the farm believes is on
	// the printer; nil when unknown.
	Plate *PlateState `json:"plate,omitempty"`

	// OfflineSince, filled by the server for an offline printer, is when it was
	// last seen online (zero: not known).
	OfflineSince time.Time `json:"offline_since,omitzero"`

	UpdatedAt time.Time `json:"updated_at"`
}

// NozzleOf is the nozzle of an extruder (the only one when the printer has
// one, also when the extruder is unknown); nil when unknown.
func (s Status) NozzleOf(extruder int) *Extruder {
	if len(s.Extruders) == 1 {
		return &s.Extruders[0]
	}
	for i := range s.Extruders {
		if extruder >= 0 && s.Extruders[i].ID == extruder {
			return &s.Extruders[i]
		}
	}
	return nil
}

// NewStatus returns the initial offline status for a configured printer.
func NewStatus(c Config) Status {
	return Status{
		ID: c.ID, Label: c.Label, Name: c.Name, Brand: c.Brand, Model: c.Model, Host: c.Host,
		State: StateOffline, RemainingMin: -1,
		Extruders: []Extruder{}, AMS: []AMSUnit{}, Trays: []Tray{}, Errors: []HMSError{},
	}
}

// Event is something worth recording or notifying about.
type Event struct {
	ID        int64          `json:"id,omitempty"`
	PrinterID string         `json:"printer_id"`
	Time      time.Time      `json:"time"`
	Kind      string         `json:"kind"`
	Message   string         `json:"message"`
	Data      map[string]any `json:"data,omitempty"`
}

// Identity is what the server learns about a printer on the network and keeps
// between restarts, so a printer can be found again after its IP address changes.
type Identity struct {
	Serial     string    `json:"serial"`
	IP         string    `json:"ip"`
	MAC        string    `json:"mac"`
	ConfigHost string    `json:"config_host"` // host from the config when the identity was saved
	Model      string    `json:"model"`
	Firmware   string    `json:"firmware"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// IdentityStore persists printer identities.
type IdentityStore interface {
	LoadIdentity(ctx context.Context, printerID string) (Identity, bool, error)
	SaveIdentity(ctx context.Context, printerID string, id Identity) error
}

// Sink receives status snapshots from drivers.
type Sink interface {
	UpdateStatus(Status)
}

// HostCheck tells whether another farm printer (not selfID) is online at host.
// A driver whose old address is taken by another printer knows its own printer
// moved and looks for it at once instead of waiting for the next periodic sweep.
type HostCheck func(host, selfID string) bool

// Relocatable is a driver that takes an address found for its printer by a
// network scan started by a person.
type Relocatable interface {
	MovedTo(host string)
}

// Driver connects to one printer and keeps pushing its status into a Sink.
type Driver interface {
	ID() string
	// Run blocks until ctx is cancelled, reconnecting as needed.
	Run(ctx context.Context, sink Sink) error
}

// BedJob is a finished or stopped print waiting to be taken off the bed.
type BedJob struct {
	JobID  int64     `json:"job_id"`
	Name   string    `json:"name"`
	Result string    `json:"result"` // finished, failed, canceled
	Since  time.Time `json:"since"`
	// PrinterReason is what the printer said when it stopped the print itself.
	PrinterReason string `json:"printer_reason,omitempty"`
	// Pieces are the pieces on the plate of a serial task and Good how many
	// count as good so far (0, 0 for an ordinary print).
	Pieces int `json:"pieces,omitempty"`
	Good   int `json:"good,omitempty"`
	// Kinds are the pieces of every kind when the plate holds several.
	Kinds []BedKind `json:"kinds,omitempty"`
}

// BedKind is one kind of product on the plate of a mixed print.
type BedKind struct {
	Name   string `json:"name"`
	Pieces int    `json:"pieces"`
	Good   int    `json:"good"`
}

// JobPlate is the plate of a slicer project a print is.
type JobPlate struct {
	Plate int    `json:"plate"`
	Name  string `json:"name,omitempty"` // the plate's name in the slicer
}

// PlateState is the build plate on a printer and how the farm knows it.
type PlateState struct {
	Type   string    `json:"type"`           // plate type id (package plates), e.g. "textured_pei"
	Source string    `json:"source"`         // manual, printer (read by the printer), camera
	Code   string    `json:"code,omitempty"` // marker code the printer read
	At     time.Time `json:"at"`
	// Unit is the plate itself (one of the farm's plates, 0 = not known),
	// UnitName its name, Side its side up (1, 2; 0 = not known) and UnitHow
	// how the farm knows them: manual, only (the one plate of the type the
	// printer has), kept (the same plate read again), mark (its mark seen).
	Unit     int64  `json:"unit,omitempty"`
	UnitName string `json:"unit_name,omitempty"`
	Side     int    `json:"side,omitempty"`
	UnitHow  string `json:"unit_how,omitempty"`
}

// PlateReader is a printer that can read the type of its build plate on
// request (it moves the head over the plate's marker).
type PlateReader interface {
	ReadPlate(ctx context.Context, home bool) error
}

// BedChecker is a printer that can look with its camera whether something
// lies on its bed (it parks the head and moves the bed down a little).
// textured: a textured PEI plate is on it, which needs another comparison.
type BedChecker interface {
	CheckBed(ctx context.Context, textured bool) (found bool, err error)
}

// Busy tells that a printer has a job under way.
func (s Status) Busy() bool {
	switch s.State {
	case StatePrinting, StatePreparing, StatePaused, StateCalibrating:
		return true
	}
	return false
}

// PlatePresenter is a printer that can move its bed where the chamber camera
// sees the plate.
type PlatePresenter interface {
	PresentPlate(ctx context.Context) error
}

// PlateMismatch is the Bambu print error "the build plate is not the one the
// print file asks for".
const PlateMismatch = "0500_8051"

// Canceled tells a print stopped by a person from a failed one.
func Canceled(st Status) bool {
	switch st.PrintError {
	case "0300_400C", "0500_400E": // Bambu: task canceled
		return true
	}
	return st.RawState == "cancelled" // Klipper
}
