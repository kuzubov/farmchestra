package printer

import (
	"context"
	"errors"
)

// Action is a user command sent to a printer.
type Action string

const (
	ActionPause    Action = "pause"
	ActionResume   Action = "resume"
	ActionStop     Action = "stop"
	ActionLightOn  Action = "light_on"
	ActionLightOff Action = "light_off"
	// Continuous camera recording to the printer storage.
	ActionRecordOn  Action = "record_on"
	ActionRecordOff Action = "record_off"
	// ActionIdentify makes the printer show itself to a person standing at the
	// rack: it blinks its light, or moves its bed when it has no light.
	ActionIdentify Action = "identify"
)

// Valid reports whether a is a known action.
func (a Action) Valid() bool {
	switch a {
	case ActionPause, ActionResume, ActionStop, ActionLightOn, ActionLightOff, ActionRecordOn, ActionRecordOff, ActionIdentify:
		return true
	}
	return false
}

var (
	// ErrUnsupported: the printer or its driver cannot do this.
	ErrUnsupported = errors.New("not supported by this printer")
	// ErrOffline: no connection to the printer right now.
	ErrOffline = errors.New("printer is offline")
	// ErrNoAck: the command was sent but the printer did not confirm it in time.
	ErrNoAck = errors.New("sent, but the printer did not confirm")
)

// RejectedError is returned when the printer refused a command.
type RejectedError struct{ Reason string }

func (e *RejectedError) Error() string { return "printer rejected the command: " + e.Reason }

// Commander is implemented by drivers that can control the printer.
type Commander interface {
	Command(ctx context.Context, a Action) error
}

// Identifier is implemented by drivers that can make the printer visibly react
// (blink the light, move the bed), so a person can tell which physical printer it is.
type Identifier interface {
	// Identify returns how the printer showed itself, e.g. "light" or "bed".
	Identify(ctx context.Context) (string, error)
}

// SlotSetting says what filament an AMS slot holds, for spools without a tag.
type SlotSetting struct {
	Unit      int    // AMS unit id as reported by the printer
	Slot      int    // slot within the unit
	ProfileID string // filament id, e.g. GFA01
	Type      string // PLA, PETG, ...
	Color     string // RRGGBB
	NozzleMin int    // nozzle temperature range of the filament
	NozzleMax int
	// NozzleDiameter of the extruder the slot feeds, for the flow calibration
	// choice (mm, e.g. 0.4).
	NozzleDiameter float64
}

// SlotSetter is implemented by drivers that can tell the printer what a slot
// holds (as a person does on the printer's screen).
type SlotSetter interface {
	SetSlot(ctx context.Context, s SlotSetting) error
}

// SlotClearer is implemented by drivers whose printer keeps the description of
// a spool taken out and can be told to forget it. A slot without a spool may
// be refused.
type SlotClearer interface {
	ClearSlot(ctx context.Context, unit, slot int) error
}

// ChipReader is implemented by drivers that can have an AMS read the chip
// (RFID tag) of the spool in a slot. The answer comes in the printer's reports.
type ChipReader interface {
	ReadChip(ctx context.Context, unit, slot int) error
	// ReadsAtStart tells whether the unit reads its spools by itself when the
	// printer is switched on.
	ReadsAtStart(unit int) bool
}
