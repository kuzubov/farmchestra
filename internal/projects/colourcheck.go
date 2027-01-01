package projects

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kuzubov/farmchestra/internal/slicer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Bambu Studio sometimes prints a layer of a multi-colour project with the
// wrong filament. Seen with 02.09.02.65 slicing for single-nozzle printers
// (H2S, A2L): when a part of another filament reaches the top layer of an
// object, every layer of it but the top one gets the object's own filament
// (stamps made to have two white top layers came out with one). OrcaSlicer
// slices the same project right. So a multi-colour project sliced by Bambu
// Studio is sliced by OrcaSlicer too, and the filaments of every layer are
// compared: when they differ, the OrcaSlicer print file is used.
//
// A two-nozzle printer (H2D) has the same mistake when all filaments print
// from one nozzle, but not with a nozzle each. Which it is, is known only when
// the slots are chosen, so a print is compared again (see likeBackground).

// ColourCheck is what the comparison of the filaments per layer found.
type ColourCheck struct {
	// State: ok (Bambu Studio and OrcaSlicer agree), fixed (they differ: the
	// OrcaSlicer print file is used), differs (they differ and only the Bambu
	// Studio print file is there), unchecked (OrcaSlicer could not slice it or
	// the layers cannot be compared).
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
}

// Usable reports whether a check result can be reused for a later slicing of
// the same project version.
func (c *ColourCheck) Usable() bool { return c != nil && (c.State == "ok" || c.State == "fixed") }

// layerColours is, per layer (z in 1/100 mm), the filament (1-based) and how
// much of it the objects get (mm of filament).
type layerColours map[int]map[int]float64

var (
	bambuSwitchRe = regexp.MustCompile(`^M620 S(\d+)A`)
	toolRe        = regexp.MustCompile(`^T(\d+)\s*(;.*)?$`)
	extrudeRe     = regexp.MustCompile(`^G[123]\s.*\bE(-?[\d.]+)`)
	g92Re         = regexp.MustCompile(`^G92\s.*\bE(-?[\d.]+)`)
)

// readLayerColours reads the filaments each layer of a G-code puts into the
// objects: prime/wipe tower, flushing and custom G-code are left out.
func readLayerColours(r io.Reader) layerColours {
	out := layerColours{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	z, fil, feature := -1, 0, ""
	relative, lastE, tower := true, 0.0, false
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			continue
		}
		if line[0] == ';' {
			switch {
			case strings.HasPrefix(line, "; Z_HEIGHT:"):
				z = zKey(strings.TrimSpace(line[len("; Z_HEIGHT:"):]))
			case strings.HasPrefix(line, ";Z:"):
				z = zKey(strings.TrimSpace(line[len(";Z:"):]))
			case strings.HasPrefix(line, "; FEATURE:"):
				feature = strings.ToLower(strings.TrimSpace(line[len("; FEATURE:"):]))
			case strings.HasPrefix(line, ";TYPE:"):
				feature = strings.ToLower(strings.TrimSpace(line[len(";TYPE:"):]))
			case strings.HasPrefix(line, "; WIPE_TOWER_START"):
				tower = true
			case strings.HasPrefix(line, "; WIPE_TOWER_END"):
				tower = false
			}
			continue
		}
		if m := bambuSwitchRe.FindStringSubmatch(line); m != nil {
			if n, _ := strconv.Atoi(m[1]); n < 255 {
				fil = n + 1
			}
			continue
		}
		if m := toolRe.FindStringSubmatch(line); m != nil {
			// Bambu Studio writes T1000 and up for other things.
			if n, _ := strconv.Atoi(m[1]); n < 255 {
				fil = n + 1
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "M83"):
			relative = true
			continue
		case strings.HasPrefix(line, "M82"):
			relative = false
			continue
		}
		if m := g92Re.FindStringSubmatch(line); m != nil {
			lastE, _ = strconv.ParseFloat(m[1], 64)
			continue
		}
		m := extrudeRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		e, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		d := e
		if !relative {
			d, lastE = e-lastE, e
		}
		if d <= 0 || z < 0 || fil == 0 || tower || !objectFeature(feature) {
			continue
		}
		if out[z] == nil {
			out[z] = map[int]float64{}
		}
		out[z][fil] += d
	}
	return out
}

// objectFeature tells the extrusions that belong to the objects themselves:
// not the prime/wipe tower, custom G-code, brim or skirt (the slicers decide
// on a brim each in their own way).
func objectFeature(f string) bool {
	if f == "" || f == "custom" {
		return false
	}
	for _, not := range []string{"tower", "brim", "skirt"} {
		if strings.Contains(f, not) {
			return false
		}
	}
	return true
}

func zKey(s string) int {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return -1
	}
	return int(math.Round(f * 100))
}

// printColours reads the filaments per layer of every plate of a print file:
// a sliced 3MF (Metadata/plate_N.gcode) or a G-code file (plate given).
func printColours(path string, plate int) (map[int]layerColours, error) {
	out := map[int]layerColours{}
	if strings.HasSuffix(strings.ToLower(path), ".3mf") {
		z, err := zip.OpenReader(path)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		for _, f := range z.File {
			m := plateGcodeRe.FindStringSubmatch(f.Name)
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[1])
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			out[n] = readLayerColours(rc)
			rc.Close()
		}
		return out, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if plate == 0 {
		plate = 1
	}
	out[plate] = readLayerColours(f)
	return out, nil
}

// outputColours reads the filaments per layer of every plate of a slicing.
func outputColours(outs []Output) (map[int]layerColours, error) {
	all := map[int]layerColours{}
	for _, o := range outs {
		c, err := printColours(o.Path, o.Plate)
		if err != nil {
			return nil, err
		}
		for k, v := range c {
			all[k] = v
		}
	}
	return all, nil
}

// Thresholds of the comparison: a filament counts on a layer from minUse mm
// of it; the two slicings differ there when one of them has it and the other
// has almost none (less than minUse and less than a quarter).
const (
	colourMinUse = 3.0
	colourShare  = 0.25
)

// compareColours compares the filaments per layer of a slicing (got) with a
// reference slicing (want). ok is false when the layers cannot be compared
// (other layer heights); diff describes where they differ ("" = alike).
func compareColours(got, want map[int]layerColours) (diff string, ok bool) {
	var plates []int
	for p := range want {
		plates = append(plates, p)
	}
	sort.Ints(plates)
	var parts []string
	for _, p := range plates {
		g, w := got[p], want[p]
		if g == nil {
			return "", false
		}
		common := 0
		var zs []int
		for z := range w {
			if _, ok := g[z]; ok {
				common++
				zs = append(zs, z)
			}
		}
		if n := max(len(g), len(w)); n == 0 || float64(common) < 0.8*float64(n) {
			return "", false
		}
		sort.Ints(zs)
		var bad []string
		for _, z := range zs {
			fils := map[int]bool{}
			for f := range g[z] {
				fils[f] = true
			}
			for f := range w[z] {
				fils[f] = true
			}
			var lost, extra []int
			for f := range fils {
				a, b := g[z][f], w[z][f]
				if max(a, b) < colourMinUse || min(a, b) >= colourMinUse || min(a, b) >= colourShare*max(a, b) {
					continue
				}
				if a < b {
					lost = append(lost, f)
				} else {
					extra = append(extra, f)
				}
			}
			if len(lost) == 0 && len(extra) == 0 {
				continue
			}
			sort.Ints(lost)
			sort.Ints(extra)
			s := strconv.FormatFloat(float64(z)/100, 'f', -1, 64) + " mm"
			if len(lost) > 0 {
				s += " misses filament " + joinInts(lost)
			}
			if len(extra) > 0 {
				if len(lost) > 0 {
					s += ","
				}
				s += " gets filament " + joinInts(extra)
			}
			bad = append(bad, s)
		}
		if len(bad) == 0 {
			continue
		}
		head := ""
		if len(plates) > 1 {
			head = fmt.Sprintf("plate %d: ", p)
		}
		more := ""
		if len(bad) > 3 {
			more = fmt.Sprintf(" and %d more layers", len(bad)-3)
			bad = bad[:3]
		}
		parts = append(parts, head+"layer "+strings.Join(bad, "; layer ")+more)
	}
	return strings.Join(parts, "; "), true
}

func joinInts(l []int) string {
	s := make([]string, len(l))
	for i, v := range l {
		s[i] = strconv.Itoa(v)
	}
	return strings.Join(s, ", ")
}

// checkColours slices the project in (already prepared) with OrcaSlicer next
// to the Bambu Studio slicing in work and compares the filaments per layer.
// When they differ, the OrcaSlicer print files replace those in work and the
// outputs are read again. only is the one plate to slice, 0 = every plate.
func (m *Manager) checkColours(ctx context.Context, p *store.Project, f store.ProjectFile, in, work, base string,
	sliced3MF bool, only int, outs []Output) (*ColourCheck, []Output, error) {
	if m.slicing.paths.OrcaSlicer == "" {
		return &ColourCheck{State: "unchecked", Text: "OrcaSlicer is not installed: the colours of the layers are not checked"}, outs, nil
	}
	ref := work + "_orca"
	defer os.RemoveAll(ref)
	res, err := slicer.SlicePlate(ctx, m.slicing.paths, "orca", in, ref, base, sliced3MF, only)
	if err != nil {
		if ctx.Err() != nil {
			return nil, outs, ctx.Err()
		}
		m.log.Info("colour check: OrcaSlicer could not slice the project", "project", p.Code, "file", f.Path, "err", err)
		return &ColourCheck{State: "unchecked", Text: "OrcaSlicer could not slice it to check the colours of the layers"}, outs, nil
	}
	got, err := outputColours(outs)
	if err != nil {
		return nil, outs, err
	}
	var refOuts []Output
	for _, o := range res.Outputs {
		refOuts = append(refOuts, Output{Name: filepath.Base(o.Path), Plate: o.Plate, Path: o.Path})
	}
	want, err := outputColours(refOuts)
	if err != nil || len(refOuts) != len(outs) {
		return &ColourCheck{State: "unchecked", Text: "the OrcaSlicer print files cannot be compared"}, outs, nil
	}
	diff, ok := compareColours(got, want)
	switch {
	case !ok:
		return &ColourCheck{State: "unchecked", Text: "the layers of Bambu Studio and OrcaSlicer differ (layer heights): colours not checked"}, outs, nil
	case diff == "":
		return &ColourCheck{State: "ok"}, outs, nil
	}
	text := "Bambu Studio put the wrong filament on some layers (" + diff + "): sliced with OrcaSlicer instead"
	m.log.Warn("colour check: Bambu Studio and OrcaSlicer differ, OrcaSlicer print file used", "project", p.Code,
		"file", f.Path, "diff", diff)
	// The OrcaSlicer print files take the place of Bambu Studio's.
	for _, o := range outs {
		_ = os.Remove(o.Path)
	}
	var list []Output
	for _, o := range refOuts {
		if err := os.Rename(o.Path, filepath.Join(work, o.Name)); err != nil {
			return &ColourCheck{State: "differs", Text: "Bambu Studio put the wrong filament on some layers (" + diff + ")"}, nil,
				fmt.Errorf("colour check: %w", err)
		}
		list = append(list, Output{Name: o.Name, Plate: o.Plate})
	}
	b, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(work, outputsFile), b, 0o644); err != nil {
		return nil, nil, err
	}
	outs, _, err = readOutputs(work, f)
	return &ColourCheck{State: "fixed", Text: text}, outs, err
}

// colourHint is the colour check of the background slicing of f (switched
// to model, "" = its own model) for the project as it is now; nil when none.
func (m *Manager) colourHint(f store.ProjectFile, model string) *ColourCheck {
	key := sliceKey{file: f.ID}
	if model != "" && !SameModel(PrinterModel(f), model) {
		key.model = squash(model)
	}
	m.slicing.mu.Lock()
	defer m.slicing.mu.Unlock()
	st := m.slicing.state[key]
	if st == nil || st.State != "done" || !st.source.Equal(f.ModTime) || st.Colours == nil {
		return nil
	}
	c := *st.Colours
	return &c
}

// likeBackground tells whether the print files outs have the same filaments on
// every layer as the background slicing of f (switched to model, "" = its own
// model), which OrcaSlicer agreed with. It costs no slicing. false when they
// differ or cannot be compared: then OrcaSlicer has to be asked.
func (m *Manager) likeBackground(f store.ProjectFile, model string, outs []Output) bool {
	key := sliceKey{file: f.ID}
	if model != "" && !SameModel(PrinterModel(f), model) {
		key.model = squash(model)
	}
	m.slicing.mu.Lock()
	var ref []Output
	if st := m.slicing.state[key]; st != nil && st.State == "done" && st.source.Equal(f.ModTime) {
		ref = append(ref, st.outputs...)
	}
	m.slicing.mu.Unlock()
	if len(ref) == 0 {
		return false
	}
	want, err := outputColours(ref)
	if err != nil {
		return false
	}
	got, err := outputColours(outs)
	if err != nil {
		return false
	}
	diff, ok := compareColours(got, want)
	return ok && diff == ""
}

// readColourCheck reads the colour check kept with a cached slicing.
func readColourCheck(dir string) *ColourCheck {
	b, err := os.ReadFile(filepath.Join(dir, coloursFile))
	if err != nil {
		return nil
	}
	var c ColourCheck
	if json.Unmarshal(b, &c) != nil || c.State == "" {
		return nil
	}
	return &c
}
