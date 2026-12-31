package plates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log/slog"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Where the farm knows a plate from.
const (
	SourceManual  = "manual"
	SourcePrinter = "printer"
	SourceCamera  = "camera"
)

// Drivers gives the driver of a printer.
type Drivers interface {
	Driver(id string) (printer.Driver, bool)
}

// Snapshotter takes a chamber camera picture of a printer now.
type Snapshotter interface {
	FreshSnapshot(ctx context.Context, id string) ([]byte, time.Time, error)
}

// Lights reads and switches the chamber lights (fleet.Fleet).
type Lights interface {
	LightState(id string) string // on, off, "" = no light / unknown
	SetLight(ctx context.Context, id string, on bool) error
}

// Manager keeps the plate of every printer: in the database and on the
// printer status (hub). A code the printer reports (it reads the plate at the
// start of every print) replaces what the farm knew.
type Manager struct {
	log     *slog.Logger
	store   *store.Store
	hub     *hub.Hub
	drivers Drivers
	camera  Snapshotter // may be nil
	lights  Lights      // may be nil

	mu      sync.Mutex
	codes   map[string]string // last plate code seen from each printer
	refused map[string]bool   // the printer shows the "wrong plate" error
	reading map[string]*readCall
	looking map[string]bool      // beds being looked at (BedFree)
	vouched map[string]bool      // beds a person vouched for, until the next print
	emptyAt map[string]time.Time // when a bed was last seen empty
	online  map[string]bool      // last online state seen of each printer (absent = no status yet)
	offAt   map[string]time.Time // when a printer was seen going offline

	// AutoDelay is how long a printer that has just come online is left to
	// settle before its plate is checked; 0 turns the check off.
	AutoDelay time.Duration
	// OnBed, when set, is told that the printer saw something on a bed the farm
	// took for clear.
	OnBed func(ctx context.Context, id string)
	// BeforeAuto, when set, waits for other work a printer does after it was
	// switched on (the AMS reading chips) before its plate is checked.
	BeforeAuto func(ctx context.Context, id string)
}

// Reading reports whether the plate or the bed of a printer is being checked now.
func (m *Manager) Reading(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reading[id] != nil || m.looking[id]
}

// readCall is a plate check in progress; other callers wait for its result.
type readCall struct {
	done chan struct{}
	p    *printer.PlateState
	err  error
}

// New creates the manager; Run must be started.
func New(log *slog.Logger, st *store.Store, h *hub.Hub, drivers Drivers, camera Snapshotter, lights Lights) *Manager {
	return &Manager{log: log, store: st, hub: h, drivers: drivers, camera: camera, lights: lights,
		codes: map[string]string{}, reading: map[string]*readCall{}, looking: map[string]bool{},
		vouched: map[string]bool{}, emptyAt: map[string]time.Time{}, refused: map[string]bool{},
		online: map[string]bool{}, offAt: map[string]time.Time{}, AutoDelay: 20 * time.Second}
}

// Load puts the stored plates on the printers.
func (m *Manager) Load(ctx context.Context) error {
	list, err := m.store.PrinterPlates(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range list {
		m.codes[p.PrinterID] = p.Code
		if p.Plate != "" {
			ps := &printer.PlateState{Type: p.Plate, Source: p.Source, Code: p.Code, At: p.At, Unit: p.Unit, Side: p.Side, UnitHow: p.UnitHow}
			if p.Unit > 0 {
				if u, err := m.store.PlateUnit(ctx, p.Unit); err == nil && u != nil {
					ps.UnitName = u.Name
				}
			}
			m.hub.SetPlate(p.PrinterID, ps)
		}
	}
	return nil
}

// Run follows the plate codes the printers report until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	updates, unsubscribe := m.hub.Subscribe()
	defer unsubscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-updates:
			if !ok {
				return
			}
			if msg.Type == "status" && msg.Printer != nil {
				m.printing(*msg.Printer)
				m.seen(ctx, *msg.Printer)
				m.cameOnline(ctx, *msg.Printer)
			}
		}
	}
}

// seen records a plate code that is new from the printer. A code the printer
// keeps reporting is not taken again: the plate may have been swapped by hand
// since it was read. When the printer refuses a print for the plate it has
// just read the plate, so its code is taken even when it did not change.
func (m *Manager) seen(ctx context.Context, st printer.Status) {
	if st.PlateCode == "" {
		return
	}
	m.mu.Lock()
	last, known := m.codes[st.ID]
	m.codes[st.ID] = st.PlateCode
	refused := st.PrintError == printer.PlateMismatch && !m.refused[st.ID]
	m.refused[st.ID] = st.PrintError == printer.PlateMismatch
	m.mu.Unlock()
	if known && last == st.PlateCode && !refused {
		return
	}
	if _, err := m.fromCode(ctx, st.ID, st.PlateCode); err != nil {
		m.log.Warn("plate code", "printer", st.ID, "code", st.PlateCode, "err", err)
	}
}

// offlineMin is how long a printer must have been away to count as switched
// off and on again; a short network gap is not a power cycle.
const offlineMin = 2 * time.Minute

// cameOnline checks the plate of a printer that has just been switched on: a
// plate may have been swapped while it was off. At the farm's own start a
// printer that is already on is checked only when its plate is not known.
func (m *Manager) cameOnline(ctx context.Context, st printer.Status) {
	if m.switchedOn(st, time.Now()) && m.AutoDelay > 0 {
		go m.autoRead(ctx, st.ID)
	}
}

// switchedOn follows the online state of a printer and tells whether its
// plate should be checked now (see cameOnline).
func (m *Manager) switchedOn(st printer.Status, now time.Time) bool {
	m.mu.Lock()
	was, seenBefore := m.online[st.ID]
	m.online[st.ID] = st.Online
	if !st.Online {
		switch {
		case !seenBefore:
			m.offAt[st.ID] = time.Time{} // off since before the farm started: long enough
		case was:
			m.offAt[st.ID] = now
		}
		m.mu.Unlock()
		return false
	}
	offAt, wasOff := m.offAt[st.ID]
	delete(m.offAt, st.ID)
	m.mu.Unlock()
	if was || !(st.ReadsPlate || st.CameraPlate) {
		return false
	}
	// A plate that is known stays unless the printer was off long enough
	// for a power cycle. Printers off when the farm started count as off.
	return st.Plate == nil || (seenBefore && wasOff && now.Sub(offAt) >= offlineMin)
}

// autoRead checks the plate of a printer that came online once it settled,
// only when it is idle and the farm knows its bed is clear: the check moves
// the bed (and homes the printer), which must not hit a print left on it.
func (m *Manager) autoRead(ctx context.Context, id string) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(m.AutoDelay):
	}
	if m.BeforeAuto != nil {
		m.BeforeAuto(ctx, id)
	}
	st, ok := m.hub.Get(id)
	switch {
	case !ok || !st.Online:
		return
	case st.BedJob != nil:
		m.log.Info("plate not checked after power-on: the bed is not cleared", "printer", id)
		return
	case st.State != printer.StateIdle && st.State != printer.StateFinished:
		m.log.Info("plate not checked after power-on: the printer is busy", "printer", id, "state", st.State)
		return
	}
	c, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	p, err := m.Read(c, id)
	if err != nil {
		m.log.Warn("plate check after power-on failed", "printer", id, "err", err)
		return
	}
	m.log.Info("plate checked after power-on", "printer", id, "plate", p.Type, "source", p.Source)
}

func (m *Manager) fromCode(ctx context.Context, id, code string) (*printer.PlateState, error) {
	t, ok := ByCode(code)
	if !ok {
		return nil, fmt.Errorf("the printer read plate code %s, which the farm does not know: set the plate by hand", code)
	}
	return m.set(ctx, id, t.ID, SourcePrinter, code, nil)
}

// Set records the plate a person says is on a printer ("" = unknown).
func (m *Manager) Set(ctx context.Context, id, plate string) (*printer.PlateState, error) {
	st, ok := m.hub.Get(id)
	if !ok {
		return nil, fmt.Errorf("printer %s not found", id)
	}
	if plate == "" {
		if err := m.store.ClearPrinterPlate(ctx, id); err != nil {
			return nil, err
		}
		m.hub.SetPlate(id, nil)
		return nil, nil
	}
	if _, ok := Get(plate); !ok {
		return nil, fmt.Errorf("unknown plate type %q", plate)
	}
	// The code the printer reports now is kept, so it is not taken for a new reading.
	m.mu.Lock()
	m.codes[id] = st.PlateCode
	m.mu.Unlock()
	return m.set(ctx, id, plate, SourceManual, st.PlateCode, nil)
}

// unitPick is the plate itself someone named (or its mark told).
type unitPick struct {
	unit int64
	side int
	how  string // manual or mark
}

// SetUnit records which of the farm's plates is on a printer, with its side
// up (0 = not known), as a person says (how "manual") or as its mark tells
// (how "mark"). The plate's type becomes the printer's plate type.
func (m *Manager) SetUnit(ctx context.Context, id string, unit int64, side int, how string) (*printer.PlateState, error) {
	st, ok := m.hub.Get(id)
	if !ok {
		return nil, fmt.Errorf("printer %s not found", id)
	}
	u, err := m.store.PlateUnit(ctx, unit)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, fmt.Errorf("plate %d not found", unit)
	}
	if !u.RetiredAt.IsZero() {
		return nil, fmt.Errorf("plate %s was thrown away", u.Name)
	}
	if side < 0 || side > u.Sides {
		side = 0
	}
	if u.Sides == 1 {
		side = 1
	}
	source, code := SourceManual, st.PlateCode
	if how != "mark" {
		how = "manual"
	} else {
		source = SourceCamera
	}
	m.mu.Lock()
	m.codes[id] = st.PlateCode
	m.mu.Unlock()
	return m.set(ctx, id, u.Type, source, code, &unitPick{unit: u.ID, side: side, how: how})
}

// ForgetUnit keeps the plate type of a printer but forgets which plate it is
// (a person says it is not known).
func (m *Manager) ForgetUnit(ctx context.Context, id string) (*printer.PlateState, error) {
	st, ok := m.hub.Get(id)
	if !ok {
		return nil, fmt.Errorf("printer %s not found", id)
	}
	if st.Plate == nil {
		return nil, nil
	}
	return m.set(ctx, id, st.Plate.Type, st.Plate.Source, st.Plate.Code, &unitPick{})
}

// guessUnit is the plate of a type on a printer when it can be told without
// asking: the same plate as before (the type read again), the one plate of
// that type the printer owns, or the one plate of that type that belongs to
// no printer (it moves here from where it was; with several such plates, the
// one on no other printer when there is just one).
func (m *Manager) guessUnit(ctx context.Context, id, plate string, before *printer.PlateState) (int64, int, string, string) {
	if before != nil && before.Type == plate && before.Unit > 0 {
		return before.Unit, before.Side, before.UnitName, "kept"
	}
	units, err := m.store.PlateUnits(ctx)
	if err != nil {
		return 0, 0, "", ""
	}
	elsewhere := map[int64]bool{}
	if list, err := m.store.PrinterPlates(ctx); err == nil {
		for _, p := range list {
			if p.Unit > 0 && p.PrinterID != id {
				elsewhere[p.Unit] = true
			}
		}
	}
	var own, free, idle []store.PlateUnit
	for _, u := range units {
		if u.Type != plate || !u.RetiredAt.IsZero() {
			continue
		}
		switch {
		case u.HomePrinter == id:
			own = append(own, u)
		case u.HomePrinter == "":
			free = append(free, u)
			if !elsewhere[u.ID] {
				idle = append(idle, u)
			}
		}
	}
	pick := own
	if len(pick) == 0 {
		pick = free
		if len(free) > 1 {
			pick = idle
		}
	}
	if len(pick) != 1 {
		return 0, 0, "", ""
	}
	u := pick[0]
	side := u.LastSide
	if u.Sides < 2 {
		side = 1
	}
	return u.ID, side, u.Name, "only"
}

func (m *Manager) set(ctx context.Context, id, plate, source, code string, pick *unitPick) (*printer.PlateState, error) {
	now := time.Now()
	before, _ := m.hub.Get(id)
	p := &printer.PlateState{Type: plate, Source: source, Code: code, At: now}
	if pick != nil && pick.unit > 0 {
		p.Unit, p.Side, p.UnitHow = pick.unit, pick.side, pick.how
		if u, err := m.store.PlateUnit(ctx, pick.unit); err == nil && u != nil {
			p.UnitName = u.Name
		}
	} else if pick == nil {
		p.Unit, p.Side, p.UnitName, p.UnitHow = m.guessUnit(ctx, id, plate, before.Plate)
	}
	if err := m.store.SetPrinterPlate(ctx, store.PrinterPlate{PrinterID: id, Plate: plate, Source: source, Code: code, At: now,
		Unit: p.Unit, Side: p.Side, UnitHow: p.UnitHow}); err != nil {
		return nil, err
	}
	m.hub.SetPlate(id, p)
	// A plate the farm moved off another printer is not on that one any more.
	if p.Unit > 0 {
		for _, o := range m.hub.Snapshot() {
			if o.ID != id && o.Plate != nil && o.Plate.Unit == p.Unit {
				q := *o.Plate
				q.Unit, q.UnitName, q.Side, q.UnitHow = 0, "", 0, ""
				m.hub.SetPlate(o.ID, &q)
			}
		}
	}
	// A plate read or set while a print runs is the plate under that print.
	if j, err := m.store.OpenJob(ctx, id); err == nil && j != nil {
		if err := m.store.SetJobBuildPlate(ctx, j.ID, plate, p.Unit, p.Side); err != nil {
			m.log.Error("job build plate", "printer", id, "job", j.ID, "err", err)
		}
	}
	if before.Plate == nil || before.Plate.Type != plate || before.Plate.Unit != p.Unit || before.Plate.Side != p.Side {
		how := map[string]string{SourceManual: "set by hand", SourcePrinter: "read by the printer", SourceCamera: "seen by the camera"}[source]
		msg := fmt.Sprintf("plate: %s (%s)", Name(plate), how)
		if p.UnitName != "" {
			msg = fmt.Sprintf("plate: %s %s", Name(plate), p.UnitName)
			if p.Side > 0 {
				msg += fmt.Sprintf(", side %d", p.Side)
			}
			msg += " (" + how + ")"
		}
		m.hub.Emit(printer.Event{PrinterID: id, Time: now, Kind: "plate", Message: msg,
			Data: map[string]any{"plate": plate, "source": source, "code": code, "unit": p.Unit, "side": p.Side}})
		m.log.Info("plate", "printer", id, "plate", plate, "source", source, "code", code, "unit", p.Unit, "side", p.Side, "unit_how", p.UnitHow)
	}
	return p, nil
}

// UnitChanged refreshes the printers a plate is on after its name or retirement changed.
func (m *Manager) UnitChanged(ctx context.Context, unit int64) {
	u, _ := m.store.PlateUnit(ctx, unit)
	for _, o := range m.hub.Snapshot() {
		if o.Plate == nil || o.Plate.Unit != unit {
			continue
		}
		q := *o.Plate
		if u == nil || !u.RetiredAt.IsZero() {
			q.Unit, q.UnitName, q.Side, q.UnitHow = 0, "", 0, ""
		} else {
			q.UnitName = u.Name
		}
		m.hub.SetPlate(o.ID, &q)
	}
}

// ErrReading was returned while a plate check of the printer was running; a
// second caller now waits for the running check instead.
var ErrReading = errors.New("the plate of this printer is being checked right now")

// StoppedError is a plate check the printer broke off with an error of its own
// (homing failed because prints were still on the bed, say). Nothing may be
// printed then before a person has looked: the camera is not asked instead.
type StoppedError struct{ Text string }

func (e *StoppedError) Error() string {
	return "the printer stopped with an error: " + e.Text
}

// Read finds out which plate is on a printer: the printer reads the plate
// marker (it moves the head, and homes first when it has to); when that
// fails, or for printers that move their bed into the camera's view, the
// chamber camera tells a blue plate from the others. Others are set by hand.
func (m *Manager) Read(ctx context.Context, id string) (*printer.PlateState, error) {
	st, ok := m.hub.Get(id)
	if !ok {
		return nil, fmt.Errorf("printer %s not found", id)
	}
	if !st.Online {
		return nil, printer.ErrOffline
	}
	// One check at a time per printer; a caller that comes while one runs
	// gets its result.
	m.mu.Lock()
	if c := m.reading[id]; c != nil {
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return c.p, c.err
		}
	}
	if m.looking[id] {
		m.mu.Unlock()
		return nil, ErrLooking
	}
	c := &readCall{done: make(chan struct{})}
	m.reading[id] = c
	m.mu.Unlock()
	c.p, c.err = m.read(ctx, id, st)
	m.mu.Lock()
	delete(m.reading, id)
	m.mu.Unlock()
	close(c.done)
	return c.p, c.err
}

func (m *Manager) read(ctx context.Context, id string, st printer.Status) (*printer.PlateState, error) {
	var errs []error
	byPrinter := st.ReadsPlate
	if byPrinter && st.SeesBed && !st.Busy() && !m.knownEmpty(id) {
		// Reading homes the printer and moves the head low over the plate: a
		// print forgotten on the bed must be seen before that.
		err := m.look(ctx, id, st)
		var stopped *StoppedError
		switch {
		case errors.Is(err, ErrOnBed):
			if m.OnBed != nil {
				m.OnBed(ctx, id)
			}
			return nil, err
		case errors.As(err, &stopped), ctx.Err() != nil:
			return nil, err
		case err != nil: // nothing is known of the bed: the head stays where it is
			m.log.Warn("bed not seen, the printer does not read its plate", "printer", id, "err", err)
			errs = append(errs, err)
			byPrinter = false
		}
		st, _ = m.hub.Get(id) // looking takes the homing away
	}
	if d, ok := m.drivers.Driver(id); ok && byPrinter {
		if r, ok := d.(printer.PlateReader); ok {
			p, err := m.readByPrinter(ctx, id, r, st)
			if err == nil {
				return p, nil
			}
			m.log.Warn("plate read by the printer failed", "printer", id, "err", err)
			var stopped *StoppedError
			if errors.As(err, &stopped) {
				return nil, err
			}
			errs = append(errs, err)
		}
	}
	// The camera is a backup for printers that read their plate (there the
	// bed stands where the camera sees it, checked on an H2D), and the way for
	// printers that move their bed into view (K2). On others it would guess
	// from whatever is in the picture.
	if m.camera != nil && (st.ReadsPlate || st.CameraPlate) {
		if st.CameraPlate {
			d, ok := m.drivers.Driver(id)
			pp, ok2 := d.(printer.PlatePresenter)
			if !ok || !ok2 {
				return nil, fmt.Errorf("the farm cannot move the bed of this printer to the camera")
			}
			if err := pp.PresentPlate(ctx); err != nil {
				return nil, fmt.Errorf("moving the bed to the camera: %w", err)
			}
		}
		p, err := m.readByCamera(ctx, id, st)
		if err == nil {
			return p, nil
		}
		m.log.Warn("plate seen by the camera failed", "printer", id, "err", err)
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil, fmt.Errorf("the farm cannot check the plate of this printer: set it by hand")
	}
	return nil, errors.Join(errs...)
}

// Timing of a plate read: the code comes about 3 s after the command when the
// printer is homed; homing first takes about 40 s more.
const (
	readSettle  = 8 * time.Second  // after this an unchanged code counts as read again
	readTimeout = 30 * time.Second // homed printer
	homeTimeout = 150 * time.Second
)

func (m *Manager) readByPrinter(ctx context.Context, id string, r printer.PlateReader, st printer.Status) (*printer.PlateState, error) {
	before := st.PlateCode
	home := !st.Homed
	start := time.Now()
	if err := r.ReadPlate(ctx, home); err != nil {
		return nil, err
	}
	deadline := start.Add(readTimeout)
	seenError := st.PrintError // one from before the check says nothing about it
	var homedAt time.Time
	if home {
		deadline = start.Add(homeTimeout)
	} else {
		homedAt = start
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		cur, ok := m.hub.Get(id)
		if !ok || !cur.Online {
			return nil, printer.ErrOffline
		}
		if err := newError(cur, &seenError); err != nil {
			return nil, err
		}
		now := time.Now()
		if homedAt.IsZero() && cur.Homed {
			homedAt = now
		}
		switch {
		case cur.PlateCode != "" && cur.PlateCode != before:
		case cur.PlateCode != "" && !homedAt.IsZero() && now.Sub(homedAt) >= readSettle:
		case now.After(deadline):
			return nil, fmt.Errorf("the printer did not report the plate")
		default:
			continue
		}
		m.mu.Lock()
		m.codes[id] = cur.PlateCode
		m.mu.Unlock()
		return m.fromCode(ctx, id, cur.PlateCode)
	}
}

func (m *Manager) readByCamera(ctx context.Context, id string, st printer.Status) (*printer.PlateState, error) {
	// The light is switched on whatever the printer last said about it (a K2
	// switches it off by itself; a person may have too), and back off after.
	if m.lights != nil {
		if prev := m.lights.LightState(id); prev != "" {
			if err := m.lights.SetLight(ctx, id, true); err != nil {
				m.log.Warn("plate check: light on", "printer", id, "err", err)
			} else if prev == "off" {
				defer func() {
					c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					if err := m.lights.SetLight(c, id, false); err != nil {
						m.log.Warn("plate check: light back off", "printer", id, "err", err)
					}
				}()
			}
		}
	}
	select { // the camera adjusts to the light, the bed comes to rest
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(3 * time.Second):
	}
	jpg, _, err := m.camera.FreshSnapshot(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("camera: %w", err)
	}
	blue, err := IsBlue(jpg)
	if err != nil {
		return nil, err
	}
	// The camera only tells blue from not blue: a known plate of that colour stays.
	plate := ""
	if st.Plate != nil {
		if t, ok := Get(st.Plate.Type); ok && t.Blue == blue {
			plate = t.ID
		}
	}
	if plate == "" {
		for _, t := range Types {
			if t.Common && t.Blue == blue {
				plate = t.ID
				break
			}
		}
	}
	if plate == "" {
		return nil, fmt.Errorf("no plate type of that colour")
	}
	return m.set(ctx, id, plate, SourceCamera, "", nil)
}

// IsBlue tells from a chamber camera picture whether the plate is blue or
// turquoise: it looks at the front middle of the picture, where the bed is.
func IsBlue(jpg []byte) (bool, error) {
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return false, fmt.Errorf("camera picture: %w", err)
	}
	if l := brightness(img); l < minBrightness {
		return false, fmt.Errorf("the camera picture is too dark to see the plate (brightness %.0f): is the chamber light on?", l)
	}
	f := blueShare(img)
	switch {
	case f >= 0.4:
		return true, nil
	case f <= 0.1:
		return false, nil
	}
	return false, fmt.Errorf("the camera cannot tell the plate colour (%.0f%% blue)", f*100)
}

// minBrightness: pictures with the light on are 65-98 (of 255) on average
// (H2D, K2 Plus); a black plate in the dark must not pass for "not blue".
const minBrightness = 30

// brightness is the mean luminance of a picture.
func brightness(img image.Image) float64 {
	b := img.Bounds()
	sum, n := 0.0, 0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			r, g, bl, _ := img.At(x, y).RGBA()
			sum += 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bl>>8)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// blueShare is the share of clearly blue pixels in the bed area of a picture.
func blueShare(img image.Image) float64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	x0, x1 := b.Min.X+w*30/100, b.Min.X+w*70/100
	y0, y1 := b.Min.Y+h*70/100, b.Min.Y+h*95/100
	blue, all := 0, 0
	for y := y0; y < y1; y += 4 {
		for x := x0; x < x1; x += 4 {
			r, g, bl, _ := img.At(x, y).RGBA()
			r, g, bl = r>>8, g>>8, bl>>8
			all++
			// Cool plates: blue (Bambu SuperTack) or turquoise (Creality);
			// textured PEI is grey-beige, the K2 base plate black.
			if bl > 60 && bl > r+25 && bl+10 >= g {
				blue++
			}
		}
	}
	if all == 0 {
		return 0
	}
	return float64(blue) / float64(all)
}
