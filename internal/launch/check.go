// Package launch checks whether a print file fits a printer as it is right now
// (model, nozzle, loaded filament, state) and sends it there. Nothing is
// adapted: a file that does not fit is refused with the reasons, and the user
// fixes the printer or the file.
package launch

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Colour distances (CIE76 delta E in CIELAB, how different two colours look):
// up to exactColor counts as the same colour, up to closeColor as the same
// colour in another shade (allowed with a warning). White vs #DCDCDC is about 12.
const (
	exactColor = 5.0
	closeColor = 15.0
	// sameSpool: two spools up to this apart do not show as two colours in a print.
	sameSpool = 10.0
)

// Issue is one finding of a check.
type Issue struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// FilamentMatch is one filament of the file and the slot that would feed it.
type FilamentMatch struct {
	Slot  int     `json:"slot"` // filament number in the file (1-based)
	Type  string  `json:"type"`
	Color string  `json:"color"`
	UsedG float64 `json:"used_g,omitempty"`
	// Match: exact, close, none; under the colour rule "manual": any (a slot of
	// the material proposed by the farm), manual (the slot a person chose) or
	// material (a slot of another material: the project is sliced again with
	// that material's preset, see Sender.materials).
	Match     string           `json:"match"`
	Tray      *printer.TrayRef `json:"tray,omitempty"`
	TrayName  string           `json:"tray_name,omitempty"` // e.g. "AMS 1 slot 2", "external"
	TrayType  string           `json:"tray_type,omitempty"`
	TrayColor string           `json:"tray_color,omitempty"`
	// TrayLeftG is the filament left in the slot, known only for spools with a
	// tag (RFID); nil when unknown.
	TrayLeftG *int `json:"tray_left_g,omitempty"`
}

// Result is the outcome of a check.
type Result struct {
	OK        bool   `json:"ok"`
	PrinterID string `json:"printer_id"`
	Plate     int    `json:"plate"`
	Plates    []int  `json:"plates,omitempty"` // sliced plates to choose from
	FileModel string `json:"file_model"`
	// ModelFrom tells where FileModel came from: "file" (slicer settings) or "name".
	ModelFrom string          `json:"model_from,omitempty"`
	Nozzle    float64         `json:"nozzle,omitempty"`
	TimeS     int             `json:"time_s,omitempty"`
	WeightG   float64         `json:"weight_g,omitempty"`
	Problems  []Issue         `json:"problems"` // any problem blocks the print
	Warnings  []Issue         `json:"warnings"`
	Filaments []FilamentMatch `json:"filaments"`
	// Build plates (type ids of package plates): the one the file is sliced
	// for and the one on the printer ("" = unknown). SliceFor is the slicer's
	// name of the printer's plate when the farm has to slice for it.
	FilePlate    string `json:"file_plate,omitempty"`
	PrinterPlate string `json:"printer_plate,omitempty"`
	SliceFor     string `json:"slice_for,omitempty"`
	// BedType is the printer's name of the plate for the print command.
	BedType string `json:"-"`
	// Switch is set when the project is made for another printer model and
	// switched to this one (which presets are used).
	Switch *projects.Switch `json:"switch,omitempty"`
	// Mapping is the slot for each filament of the file (index = number - 1), for StartPrint.
	Mapping []*printer.TrayRef `json:"-"`
	// Merge: filaments that go to the slot of a filament before them are
	// printed as that one (filament -> filament, 1-based): the plate is sliced
	// without changes between them.
	Merge map[int]int `json:"merge,omitempty"`
}

func (r *Result) problem(code, format string, a ...any) {
	r.Problems = append(r.Problems, Issue{Code: code, Text: fmt.Sprintf(format, a...)})
}

func (r *Result) warn(code, format string, a ...any) {
	r.Warnings = append(r.Warnings, Issue{Code: code, Text: fmt.Sprintf(format, a...)})
}

// Check tells whether file (its name and metadata) can be printed on st now.
// plate 0 picks the only sliced plate; farmModels are the printer models in the
// farm, used to read the model from the file name when the file has none.
func Check(name string, m projects.Meta, plate int, st printer.Status, farmModels []string) Result {
	return CheckColors(name, m, plate, st, farmModels, store.ColorsFile, nil, nil)
}

// CheckColors is Check with a colour rule: store.ColorsFile wants the colours
// of the file; store.ColorsManual takes slots of the same material in any
// colour: slots names the chosen slot of a filament of the file (by its
// number), the others are proposed (nearest colour, different colours of the
// file from spools of different colours). store.ColorsSame is ColorsManual, but a filament
// with a colour in fixed (the first print of the task used it) must be
// printed in that material and colour. Under store.ColorsOne the whole task is
// one colour: once fixed has a colour, every filament must be printed in it.
func CheckColors(name string, m projects.Meta, plate int, st printer.Status, farmModels []string, colors string,
	slots map[int]printer.TrayRef, fixed map[int]store.TaskColor) Result {
	anyColor := colors == store.ColorsManual || colors == store.ColorsSame || colors == store.ColorsOne
	if colors != store.ColorsSame && colors != store.ColorsOne {
		fixed = nil
	}
	r := Result{PrinterID: st.ID, Problems: []Issue{}, Warnings: []Issue{}, Filaments: []FilamentMatch{},
		Nozzle: m.Nozzle}
	printerModel := groups.ModelOf(st)

	// The file itself.
	if !m.Sliced {
		r.problem("not_sliced", "This is not a sliced file: slice it for the printer and export the plate (.gcode.3mf or .gcode).")
		return r
	}
	isGcode := strings.HasSuffix(strings.ToLower(name), ".gcode") || strings.HasSuffix(strings.ToLower(name), ".gco")
	switch {
	case isGcode:
		plate = 0
	case len(m.GcodePlates) == 1 && (plate == 0 || plate == m.GcodePlates[0]):
		plate = m.GcodePlates[0]
	case len(m.GcodePlates) > 1:
		r.Plates = m.GcodePlates
		if plate == 0 {
			r.problem("choose_plate", "The file has %d sliced plates: choose one.", len(m.GcodePlates))
		} else if !contains(m.GcodePlates, plate) {
			r.problem("bad_plate", "Plate %d is not sliced in this file.", plate)
		}
	}
	r.Plate = plate
	if isBambu(st) && isGcode {
		r.problem("format", "Bambu printers print .gcode.3mf files: export the plate as a sliced 3MF.")
	}
	if !isBambu(st) && !isGcode {
		r.problem("format", "This printer prints .gcode files: export G-code from the slicer.")
	}

	// Which printer the file was made for.
	r.FileModel, r.ModelFrom = m.PrinterModel, "file"
	byName := projects.ModelFromName(name, farmModels)
	if r.FileModel == "" {
		r.FileModel, r.ModelFrom = byName, "name"
	}
	switch {
	case r.FileModel == "":
		r.problem("unknown_model", "The file does not say which printer it was sliced for, and its name has no printer model.")
	case !projects.SameModel(r.FileModel, printerModel):
		r.problem("wrong_model", "The file was sliced for %s, this printer is %s.", r.FileModel, printerModel)
	}
	if r.ModelFrom == "file" && byName != "" && !projects.SameModel(byName, r.FileModel) {
		r.warn("name_model", "The file name says %s, but it was sliced for %s.", byName, r.FileModel)
	}

	// The printer now.
	switch {
	case !st.Online:
		r.problem("offline", "The printer is offline.")
	case st.State == printer.StatePrinting || st.State == printer.StatePaused || st.State == printer.StatePreparing ||
		st.State == printer.StateCalibrating:
		r.problem("busy", "The printer is busy (%s).", st.State)
	case st.BedJob != nil:
		r.problem("bed", "The last print (%s) may still be on the bed: take it off and press \"Bed is clear\".", st.BedJob.Name)
	}
	if isBambu(st) && st.StorageState != "" && st.StorageState != "ok" {
		r.problem("storage", "The printer storage is not ready (%s): insert a card or drive.", st.StorageState)
	}
	for _, e := range st.Errors {
		switch e.Level {
		case "critical":
			r.problem("printer_error", "Printer error %s: %s. Look at the printer; when it is fine, confirm it on the Operator page or on the page of the printer.", e.Code, strings.TrimSuffix(orCode(e.Text), "."))
		case "warning":
			r.warn("printer_error", "Printer warning %s: %s", e.Code, orCode(e.Text))
		}
	}

	// Filament.
	r.TimeS, r.WeightG = m.TimeS, m.WeightG
	if colors == store.ColorsOne {
		fixed = oneColor(fixed, usedFilaments(m, plate))
	}
	used := withFixed(usedFilaments(m, plate), fixed)
	toldOne := false
	if p := plateOf(m, plate); p != nil {
		if p.TimeS > 0 {
			r.TimeS = p.TimeS
		}
		if p.WeightG > 0 {
			r.WeightG = p.WeightG
		}
	}
	maxSlot := 0
	for _, f := range m.Filaments {
		maxSlot = max(maxSlot, f.Slot)
	}
	for _, f := range used {
		maxSlot = max(maxSlot, f.Slot)
	}
	r.Mapping = make([]*printer.TrayRef, maxSlot)
	var matches []FilamentMatch
	if anyColor {
		if colors == store.ColorsOne {
			matches = matchOne(used, st)
		} else {
			matches = matchAnyColor(used, st)
		}
		for _, msg := range chooseSlots(used, matches, st, slots) {
			r.problem("slot", "%s", msg)
		}
	} else {
		for _, f := range used {
			matches = append(matches, matchFilament(f, st))
		}
	}
	for i, f := range used {
		fm := matches[i]
		r.Filaments = append(r.Filaments, fm)
		label := filamentLabel(f)
		switch {
		case f.Type == "":
			r.warn("filament_unknown", "Filament %d: the file does not say which material it is.", f.Slot)
		case anyColor && fm.Match == "none" && fm.Tray != nil:
			r.problem("filament", "Filament %d (%s): no %s of another colour is loaded; put one in, or choose the slot yourself.",
				f.Slot, f.Type, f.Type)
		case anyColor && fm.Match == "none":
			r.problem("filament", "Filament %d: no %s is loaded in the printer.", f.Slot, f.Type)
		case fm.Match == "none" && fm.Tray != nil:
			r.problem("filament", "Filament %d (%s) is not loaded; the closest is %s in %s.", f.Slot, label, trayLabel(fm), fm.TrayName)
		case fm.Match == "none":
			r.problem("filament", "Filament %d (%s) is not loaded in the printer.", f.Slot, label)
		case fm.Match == "close":
			r.warn("filament_shade", "Filament %d (%s): %s holds %s, a slightly different colour.", f.Slot, label, fm.TrayName, trayLabel(fm))
		}
		if fc, ok := fixed[f.Slot]; ok && fm.Match != "none" && fm.Tray != nil {
			switch d := colorDistance(fc.Color, fm.TrayColor); {
			case colors == store.ColorsOne && toldOne:
				// One spool: said once for the whole print.
			case colors == store.ColorsOne && (!sameType(fc.Type, fm.TrayType) || d > closeColor):
				toldOne = true
				r.problem("same_colors", "This task is printed in one colour, %s %s, as on the plates already printed; %s holds %s.",
					fc.Type, colorlab.Text(fc.Color), fm.TrayName, trayLabel(fm))
			case colors == store.ColorsOne && d > exactColor:
				toldOne = true
				r.warn("filament_shade", "This task is printed in %s %s, as on the plates already printed: %s holds %s, a slightly different colour.",
					fc.Type, colorlab.Text(fc.Color), fm.TrayName, trayLabel(fm))
			case !sameType(fc.Type, fm.TrayType) || d > closeColor:
				r.problem("same_colors", "Filament %d must be %s %s, as on the plates already printed for this task; %s holds %s.",
					f.Slot, fc.Type, colorlab.Text(fc.Color), fm.TrayName, trayLabel(fm))
			case d > exactColor:
				r.warn("filament_shade", "Filament %d (%s %s, as on the plates already printed): %s holds %s, a slightly different colour.",
					f.Slot, fc.Type, colorlab.Text(fc.Color), fm.TrayName, trayLabel(fm))
			}
		}
		if fm.Match != "none" && fm.Tray != nil && f.Slot >= 1 && f.Slot <= len(r.Mapping) {
			r.Mapping[f.Slot-1] = fm.Tray
		}
	}
	mergeShared(&r, used)
	lowFilament(&r)
	checkNozzleSizes(&r, m, st)
	checkPlate(&r, m, used, st)
	if len(st.Extruders) > 1 && len(used) > 0 && isBambu(st) && NozzlesFor(st, r) == nil {
		r.warn("dual_nozzle", "Two nozzles: the farm does not know which nozzle every chosen slot feeds, so the file keeps the nozzles the slicer gives the filaments; the printer checks them when the print starts.")
	}
	r.OK = len(r.Problems) == 0
	return r
}

// oneColor is the fixed colour of a task under the rule "one" for every
// filament used: the colour the first print was made in (the filament with
// the lowest number that has one), whatever filament fixed it.
func oneColor(fixed map[int]store.TaskColor, used []projects.Filament) map[int]store.TaskColor {
	first := 0
	for n, fc := range fixed {
		if fc.Color != "" && (first == 0 || n < first) {
			first = n
		}
	}
	if first == 0 {
		return nil
	}
	out := make(map[int]store.TaskColor, len(used))
	for _, f := range used {
		out[f.Slot] = fixed[first]
	}
	return out
}

// withFixed gives the filaments with a fixed colour (colour rule "same") that
// colour, so the farm proposes the slots holding it.
func withFixed(used []projects.Filament, fixed map[int]store.TaskColor) []projects.Filament {
	if len(fixed) == 0 {
		return used
	}
	out := make([]projects.Filament, len(used))
	for i, f := range used {
		if fc, ok := fixed[f.Slot]; ok && fc.Color != "" {
			f.Color = fc.Color
		}
		out[i] = f
	}
	return out
}

// isBambu tells Bambu printers (any slot, the farm sends the mapping) from
// Moonraker ones (Creality: filament N comes from CFS slot N).
func isBambu(st printer.Status) bool { return st.Brand == "bambu" }

func orCode(s string) string {
	if s == "" {
		return "no description"
	}
	return s
}

func contains(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func fmtNozzle(d float64) string { return strconv.FormatFloat(d, 'f', -1, 64) }

func plateOf(m projects.Meta, plate int) *projects.Plate {
	for i := range m.Plates {
		if m.Plates[i].Index == plate || (plate == 0 && len(m.Plates) == 1) {
			return &m.Plates[i]
		}
	}
	return nil
}

// usedFilaments are the filaments the plate prints with: from the sliced plate
// info when present, else those with a used weight, else all of the file.
func usedFilaments(m projects.Meta, plate int) []projects.Filament {
	bySlot := map[int]projects.Filament{}
	for _, f := range m.Filaments {
		bySlot[f.Slot] = f
	}
	if p := plateOf(m, plate); p != nil && len(p.Filaments) > 0 {
		out := make([]projects.Filament, 0, len(p.Filaments))
		for _, f := range p.Filaments {
			if base, ok := bySlot[f.Slot]; ok {
				if f.Type == "" {
					f.Type = base.Type
				}
				if f.Color == "" {
					f.Color = base.Color
				}
				f.Profile = base.Profile
			}
			out = append(out, f)
		}
		return out
	}
	var out []projects.Filament
	for _, f := range m.Filaments {
		if f.UsedG > 0 {
			out = append(out, f)
		}
	}
	if len(out) == 0 && len(m.Filaments) == 1 {
		out = m.Filaments
	}
	if len(out) == 0 {
		out = m.Filaments
	}
	return out
}

// matchFilament finds the slot for one filament: the loaded slot with the same
// material and the nearest colour. Bambu gets the mapping with the print
// command; for Creality the farm renumbers the tools in the G-code (Remap).
func matchFilament(f projects.Filament, st printer.Status) FilamentMatch {
	fm := FilamentMatch{Slot: f.Slot, Type: f.Type, Color: hexColor(f.Color), UsedG: f.UsedG, Match: "none"}
	if f.Type == "" {
		fm.Match = "exact" // nothing to compare: let it through with a warning
		return fm
	}
	var pick *printer.Tray
	dist := math.MaxFloat64
	for i := range st.Trays {
		t := &st.Trays[i]
		if t.Empty || !sameType(f.Type, t.Type) {
			continue
		}
		if t.Unit < 0 && !isBambu(st) {
			continue // Creality: the farm picks CFS slots only
		}
		if d := colorDistance(f.Color, t.Color); pick == nil || d < dist {
			pick, dist = t, d
		}
	}
	if pick == nil {
		return fm
	}
	fm.Tray = &printer.TrayRef{Unit: pick.Unit, Slot: pick.Slot, ExtID: pick.ExtID}
	fm.TrayName = trayName(*pick, st)
	fm.TrayType, fm.TrayColor = pick.Type, hexColor(pick.Color)
	fm.TrayLeftG = leftG(*pick)
	switch {
	case dist <= exactColor:
		fm.Match = "exact"
	case dist <= closeColor:
		fm.Match = "close"
	}
	return fm
}

// matchAnyColor finds slots under the colour rule "any": each filament of the
// file gets a loaded slot of the same material; filaments of one colour in the
// file share a slot, different colours get spools of different colours (a
// design in two colours stays two-coloured). The nearest pair of a colour of
// the file and a spool is settled first, so a colour that is loaded gets its
// own spool and the others take what is left.
func matchAnyColor(used []projects.Filament, st printer.Status) []FilamentMatch {
	out := make([]FilamentMatch, len(used))
	var open []int
	for i, f := range used {
		out[i] = matchFilament(f, st) // nearest colour of the material
		if f.Type != "" && out[i].Tray != nil {
			out[i].Match = "none" // until it gets a slot of its own below
			open = append(open, i)
		}
	}
	var given []givenSlot
	given = giveSlots(used, out, st, open, given, false)
	// A material the printer has not loaded at all: another material is
	// proposed (nearest colour), printed with that material's preset.
	open = nil
	for i, f := range used {
		if f.Type != "" && out[i].Match == "none" && !hasType(st, f.Type) {
			open = append(open, i)
		}
	}
	giveSlots(used, out, st, open, given, true)
	return out
}

// givenSlot is a spool proposed for a colour of the file.
type givenSlot struct {
	fil  projects.Filament
	tray *printer.Tray
}

// giveSlots proposes spools for the filaments open (indexes of used), the
// nearest pair first, next to the ones given already. A filament no spool is
// left for keeps the match "none". other: spools of any material.
func giveSlots(used []projects.Filament, out []FilamentMatch, st printer.Status, open []int, given []givenSlot, other bool) []givenSlot {
	open = append([]int(nil), open...)
	for len(open) > 0 {
		at, dist := -1, 0.0
		var pick *printer.Tray
		for n, i := range open {
			for k := range st.Trays {
				t := &st.Trays[k]
				if t.Empty || t.Type == "" || (!other && !sameType(used[i].Type, t.Type)) || (t.Unit < 0 && !isBambu(st)) {
					continue
				}
				d := colorDistance(used[i].Color, t.Color)
				if (pick == nil || d < dist) && !spoolGiven(used[i], t, given) {
					at, pick, dist = n, t, d
				}
			}
		}
		if pick == nil {
			break // the material is there, but its spools feed other colours
		}
		f := used[open[at]]
		given = append(given, givenSlot{f, pick})
		var rest []int
		for _, i := range open {
			if hexColor(used[i].Color) != hexColor(f.Color) || (!other && normType(used[i].Type) != normType(f.Type)) {
				rest = append(rest, i)
				continue
			}
			match := "any"
			switch {
			case other:
				match = "material"
			case dist <= exactColor && i == open[at]:
				match = "exact"
			}
			out[i] = slotMatch(out[i], pick, st, match)
		}
		open = rest
	}
	return given
}

// spoolGiven tells whether spool t cannot be proposed for f: it, or a spool of
// the same filament (linked with it in the printer, or of the same material
// and colour), feeds another colour of the file. Colours that are the same in
// the file too may come from alike spools, and so may a spool that holds the
// very colour of the file.
func spoolGiven(f projects.Filament, t *printer.Tray, given []givenSlot) bool {
	for _, g := range given {
		if g.tray == t {
			return true
		}
		if colorDistance(f.Color, g.fil.Color) <= sameSpool {
			continue
		}
		if t.Linked > 0 && t.Linked == g.tray.Linked {
			return true
		}
		if sameType(t.Type, g.tray.Type) && colorDistance(t.Color, g.tray.Color) <= sameSpool &&
			colorDistance(f.Color, t.Color) > exactColor {
			return true
		}
	}
	return false
}

// hasType tells whether a slot of the printer holds the material.
func hasType(st printer.Status, typ string) bool {
	for _, t := range st.Trays {
		if !t.Empty && sameType(typ, t.Type) && (t.Unit >= 0 || isBambu(st)) {
			return true
		}
	}
	return false
}

// chooseSlots puts the slots a person chose into the matches and tells what
// is wrong with them: an empty or unknown slot, another material, two colours
// of the file in one slot.
func chooseSlots(used []projects.Filament, matches []FilamentMatch, st printer.Status, slots map[int]printer.TrayRef) []string {
	var bad []string
	for i, f := range used {
		ref, ok := slots[f.Slot]
		if !ok {
			continue
		}
		var tray *printer.Tray
		for k := range st.Trays {
			t := &st.Trays[k]
			if t.Unit == ref.Unit && t.Slot == ref.Slot && t.ExtID == ref.ExtID {
				tray = t
			}
		}
		switch {
		case tray == nil || tray.Empty:
			bad = append(bad, fmt.Sprintf("Filament %d: the chosen slot is empty.", f.Slot))
		case tray.Type == "":
			bad = append(bad, fmt.Sprintf("Filament %d: the printer does not say which material the chosen slot %s holds.",
				f.Slot, trayName(*tray, st)))
		case tray.Unit < 0 && !isBambu(st):
			bad = append(bad, fmt.Sprintf("Filament %d: the farm feeds this printer from the CFS only.", f.Slot))
		case f.Type != "" && !sameType(f.Type, tray.Type):
			matches[i] = slotMatch(matches[i], tray, st, "material") // sliced again for that material
		default:
			matches[i] = slotMatch(matches[i], tray, st, "manual")
		}
	}
	// Different colours of the file in one slot are printed in one colour
	// (mergeShared).
	return bad
}

// slotMatch points a filament match at another slot.
func slotMatch(fm FilamentMatch, t *printer.Tray, st printer.Status, match string) FilamentMatch {
	fm.Tray = &printer.TrayRef{Unit: t.Unit, Slot: t.Slot, ExtID: t.ExtID}
	fm.TrayName = trayName(*t, st)
	fm.TrayType, fm.TrayColor = t.Type, hexColor(t.Color)
	fm.TrayLeftG = leftG(*t)
	fm.Match = match
	return fm
}

// leftG is the filament left on a spool with a tag; nil when unknown (spools
// without a tag report no real amount). The farm's own count comes first: it
// goes on where the printer does not measure (AMS Lite, CFS).
//
// Of a slot linked with others nothing is said: the printer goes on with them.
func leftG(t printer.Tray) *int {
	if t.Linked > 0 {
		return nil
	}
	if t.Spool != nil && t.Spool.LeftG != nil && !t.Spool.Guess && !t.Spool.Empty {
		g := *t.Spool.LeftG
		return &g
	}
	if !t.RFID || t.RemainG < 0 {
		return nil
	}
	g := t.RemainG
	return &g
}

// lowFilament warns when a slot holds less filament than the print takes from
// it (filaments of the file fed from one slot add up). Only a warning: the
// remaining amount is an estimate of the printer.
func lowFilament(r *Result) {
	type need struct {
		name    string
		left    int
		usedG   float64
		numbers []string
	}
	var order []string
	bySlot := map[string]*need{}
	for _, fm := range r.Filaments {
		if fm.Match == "none" || fm.Tray == nil || fm.TrayLeftG == nil || fm.UsedG <= 0 {
			continue
		}
		key := fmt.Sprintf("%d:%d:%d", fm.Tray.Unit, fm.Tray.Slot, fm.Tray.ExtID)
		n := bySlot[key]
		if n == nil {
			n = &need{name: fm.TrayName, left: *fm.TrayLeftG}
			bySlot[key] = n
			order = append(order, key)
		}
		n.usedG += fm.UsedG
		n.numbers = append(n.numbers, strconv.Itoa(fm.Slot))
	}
	for _, key := range order {
		n := bySlot[key]
		if float64(n.left) >= n.usedG {
			continue
		}
		what := "filament " + n.numbers[0]
		if len(n.numbers) > 1 {
			what = "filaments " + strings.Join(n.numbers, ", ")
		}
		r.warn("filament_low", "Not enough filament in %s: about %d g left, the print needs %.0f g (%s).",
			n.name, n.left, n.usedG, what)
	}
}

func trayName(t printer.Tray, st printer.Status) string {
	if t.Unit < 0 {
		if len(st.Extruders) > 1 {
			return fmt.Sprintf("external spool %d", t.Slot+1)
		}
		return "external spool"
	}
	name := "AMS"
	if !isBambu(st) {
		name = "CFS"
	}
	return fmt.Sprintf("%s slot %s", name, printer.SlotName(st, t))
}

// minBedTemps is the coldest first-layer bed a material sticks on, a farm rule
// against presets that heat a plate too little for it (Creality's PETG
// presets give a cool plate 35 C): Bambu's own presets never go below these.
var minBedTemps = []struct {
	prefix string
	temp   int
}{
	{"PCTG", 55}, {"PETG", 55}, {"PET", 55}, {"ABS", 75}, {"ASA", 75}, {"PC", 85},
}

// minBedTemp is the coldest bed for a filament type, 0 when the farm has no rule.
func minBedTemp(kind string) int {
	k := strings.ToUpper(strings.TrimSpace(kind))
	for _, m := range minBedTemps {
		if k == m.prefix || strings.HasPrefix(k, m.prefix+"-") || strings.HasPrefix(k, m.prefix+" ") ||
			(m.prefix != "PET" && m.prefix != "PC" && strings.HasPrefix(k, m.prefix)) {
			return m.temp
		}
	}
	return 0
}

// bedTooCold stops a print whose filament gets a bed too cold to stick on.
func bedTooCold(r *Result, slot int, label, kind string, temp int, plate string) bool {
	if min := minBedTemp(kind); min > 0 && temp > 0 && temp < min {
		r.problem("plate_temp", "Filament %d (%s) gets only %d C on the %s, too cold for %s (at least %d C): put another plate on the printer, or set the right one on the printer page.",
			slot, label, temp, plate, strings.ToUpper(kind), min)
		return true
	}
	return false
}

// plateName is the name of a plate type id.
func plateName(id string) string {
	if t, ok := plates.Get(id); ok {
		return t.Name
	}
	return id
}

func filamentLabel(f projects.Filament) string {
	if f.Color == "" {
		return f.Type
	}
	return f.Type + " " + colorlab.Text(f.Color)
}

func trayLabel(fm FilamentMatch) string {
	if fm.TrayColor == "" {
		return fm.TrayType
	}
	return fm.TrayType + " " + colorlab.Text(fm.TrayColor)
}

// sameType compares materials by their base name: "PLA" and "PLA Matte" are
// both PLA; "PETG-HF" and "PETG" are different materials.
func sameType(a, b string) bool {
	na, nb := normType(a), normType(b)
	return na != "" && na == nb
}

func normType(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if i := strings.IndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	return s
}

// hexColor normalizes "#rrggbb", "rrggbbaa" and similar to "#RRGGBB" (see-through: "#RRGGBB80").
func hexColor(s string) string { return colorlab.Hex(s) }

func colorDistance(a, b string) float64 { return colorlab.Distance(a, b) }

// NozzlesFor is the printer extruder of every filament of the file that has a
// slot (filament number -> extruder id) on a Bambu printer with more than one
// nozzle: the farm slices the print with each filament on the nozzle its slot
// feeds. nil when there is nothing to fix or a slot's nozzle is not known.
func NozzlesFor(st printer.Status, r Result) map[int]int {
	if !isBambu(st) || len(st.Extruders) < 2 {
		return nil
	}
	out := map[int]int{}
	for _, f := range r.Filaments {
		if f.Tray == nil {
			continue
		}
		e := -1
		for _, t := range st.Trays {
			if t.Unit == f.Tray.Unit && t.Slot == f.Tray.Slot && t.ExtID == f.Tray.ExtID {
				e = t.Extruder
			}
		}
		if e < 0 {
			return nil
		}
		out[f.Slot] = e
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nozzleName names a printer extruder: "left nozzle", or "nozzle 2".
func nozzleName(st printer.Status, e int) string {
	for _, x := range st.Extruders {
		if x.ID == e {
			switch x.Label {
			case "L":
				return "left nozzle"
			case "R":
				return "right nozzle"
			}
		}
	}
	return fmt.Sprintf("nozzle %d", e+1)
}

// checkNozzles compares the nozzle the sliced plate gives each filament with
// the nozzle its slot feeds (want, from NozzlesFor).
func checkNozzles(r *Result, m projects.Meta, plate int, st printer.Status, want map[int]int) {
	var maps []int
	for _, p := range m.Plates {
		if p.Index == plate || (plate == 0 && len(m.Plates) == 1) {
			maps = p.FilamentMaps
		}
	}
	if len(maps) == 0 {
		r.problem("nozzle_map", "The sliced file does not say which nozzle prints each filament.")
		return
	}
	for _, f := range r.Filaments {
		e, ok := want[f.Slot]
		if !ok {
			continue
		}
		got := -1
		if f.Slot <= len(maps) {
			got = projects.PrinterExtruder(m.PhysicalExtruders, maps[f.Slot-1])
		}
		if got != e {
			r.problem("nozzle_map", "Filament %d would print from the %s, but %s feeds the %s.", f.Slot,
				nozzleName(st, got), f.TrayName, nozzleName(st, e))
		}
	}
}

// checkNozzleSizes refuses a file sliced for another nozzle size than a
// nozzle it prints with has. Nothing is adapted. On two-nozzle printers the
// nozzles the filaments' slots feed are compared (all nozzles when that is not
// known), each with the size the file gives that nozzle.
func checkNozzleSizes(r *Result, m projects.Meta, st printer.Status) {
	if (m.Nozzle == 0 && len(m.Nozzles) == 0) || len(st.Extruders) == 0 {
		return
	}
	fileSize := func(e int) float64 {
		if len(st.Extruders) > 1 && len(m.Nozzles) > 1 {
			if l := projects.LogicalExtruder(m.PhysicalExtruders, e); l > 0 && l <= len(m.Nozzles) {
				return m.Nozzles[l-1]
			}
		}
		if m.Nozzle > 0 {
			return m.Nozzle
		}
		return m.Nozzles[0]
	}
	use := map[int]bool{}
	if len(st.Extruders) > 1 {
		for _, e := range NozzlesFor(st, *r) {
			use[e] = true
		}
	}
	for _, e := range st.Extruders {
		if len(use) > 0 && !use[e.ID] {
			continue
		}
		want := fileSize(e.ID)
		name := "The printer"
		if len(st.Extruders) > 1 {
			name = "The " + nozzleName(st, e.ID)
		}
		switch {
		case want == 0:
		case e.NozzleDiameter == 0:
			r.warn("nozzle_unknown", "%s does not report its nozzle size; the file needs %s mm.", name, fmtNozzle(want))
		case math.Abs(e.NozzleDiameter-want) >= 0.01:
			r.problem("nozzle", "The file is sliced for a %s mm nozzle, %s has %s mm.", fmtNozzle(want),
				strings.ToLower(name[:1])+name[1:], fmtNozzle(e.NozzleDiameter))
		}
	}
}

// checkPlate compares the build plate the file is sliced for with the plate
// on the printer. A different plate is no problem when the filaments can be
// printed on it: the farm slices the file for the printer's plate (SliceFor).
// An unknown plate is checked by the farm before the print.
func checkPlate(r *Result, m projects.Meta, used []projects.Filament, st printer.Status) {
	if st.Plate != nil {
		if pt, ok := plates.Get(st.Plate.Type); ok {
			r.PrinterPlate, r.BedType = pt.ID, pt.Key
		}
	}
	if m.BedType == "" {
		return // the file does not say: nothing to compare
	}
	ft, fileKnown := plates.BySlicer(m.BedType)
	if fileKnown {
		r.FilePlate = ft.ID
	} else if m.BedType != "" {
		r.warn("plate_type", "The file is sliced for a plate the farm does not know (%s).", m.BedType)
	}
	if st.Plate == nil {
		if st.ReadsPlate || st.CameraPlate {
			r.warn("plate_check", "The farm does not know which plate is on the printer: it checks the plate before the print.")
		} else {
			r.problem("plate_unknown", "Set which plate is on the printer (printer page).")
		}
		return
	}
	pt, ok := plates.Get(st.Plate.Type)
	if !ok {
		r.problem("plate_unknown", "Set which plate is on the printer (printer page).")
		return
	}
	r.PrinterPlate, r.BedType = pt.ID, pt.Key
	// The bed temperature the file gives each filament on the printer's plate.
	if temps := m.PlateTemps[pt.Key]; len(temps) > 0 {
		for _, f := range used {
			if f.Slot >= 1 && f.Slot <= len(temps) && temps[f.Slot-1] > 0 {
				bedTooCold(r, f.Slot, filamentLabel(f), f.Type, temps[f.Slot-1], pt.Name)
			}
		}
	}
	if !fileKnown || pt.ID == ft.ID {
		return
	}
	temps, has := m.PlateTemps[pt.Key]
	if m.PlateTemps != nil && !has {
		r.problem("plate_slicer", "The file is sliced for the %s; the printer has the %s, which the file's slicer settings do not know.",
			ft.Name, pt.Name)
		return
	}
	bad := false
	for _, f := range used {
		if f.Slot >= 1 && f.Slot <= len(temps) && temps[f.Slot-1] <= 0 {
			r.problem("plate_filament", "Filament %d (%s) cannot be printed on the %s on the printer (the file was sliced for the %s).",
				f.Slot, filamentLabel(f), pt.Name, ft.Name)
			bad = true
		}
	}
	if bad {
		return
	}
	r.SliceFor = pt.Slicer
	if st.ReadsPlate || st.CameraPlate {
		r.warn("plate_change", "The file is sliced for the %s, the printer last had the %s: the farm checks the plate before the print and slices the file for the plate it finds.",
			ft.Name, pt.Name)
		return
	}
	r.warn("plate_change", "The file is sliced for the %s, the printer has the %s: the farm slices it for the %s.",
		ft.Name, pt.Name, pt.Name)
}

// matchOne proposes one slot for every filament of the file (colour rule
// "one"): a slot of the material, nearest to the colour of the filament the
// plate uses most.
func matchOne(used []projects.Filament, st printer.Status) []FilamentMatch {
	out := make([]FilamentMatch, len(used))
	main := -1
	for i, f := range used {
		out[i] = matchFilament(f, st)
		if f.Type != "" && (main < 0 || f.UsedG > used[main].UsedG) {
			main = i
		}
	}
	if main < 0 {
		return out
	}
	want := used[main]
	var pick *printer.Tray
	dist := 0.0
	for k := range st.Trays {
		t := &st.Trays[k]
		if t.Empty || !sameType(want.Type, t.Type) || (t.Unit < 0 && !isBambu(st)) {
			continue
		}
		if d := colorDistance(want.Color, t.Color); pick == nil || d < dist {
			pick, dist = t, d
		}
	}
	if pick == nil {
		return out // the material is not loaded: told per filament
	}
	for i, f := range used {
		if f.Type != "" && !sameType(f.Type, want.Type) {
			out[i].Match = "none" // another material cannot come from this spool
			out[i].Tray = nil
			continue
		}
		match := "any"
		if colorDistance(f.Color, pick.Color) <= exactColor {
			match = "exact"
		}
		out[i] = slotMatch(out[i], pick, st, match)
	}
	return out
}

// mergeShared prints filaments of the file that go to one slot as one: the
// later filament merges into the first one in that slot.
func mergeShared(r *Result, used []projects.Filament) {
	first := map[printer.TrayRef]int{}
	var names []string
	for i, fm := range r.Filaments {
		if fm.Tray == nil || fm.Match == "none" || i >= len(used) {
			continue
		}
		into, ok := first[*fm.Tray]
		if !ok {
			first[*fm.Tray] = fm.Slot
			continue
		}
		if r.Merge == nil {
			r.Merge = map[int]int{}
		}
		r.Merge[fm.Slot] = into
		names = append(names, fmt.Sprintf("%d into %d (%s)", fm.Slot, into, fm.TrayName))
	}
	if len(names) > 0 {
		r.warn("merge", "One spool for several filaments of the file: filament %s. The plate is sliced again with them as one filament, with no colour changes.",
			strings.Join(names, ", "))
	}
}
