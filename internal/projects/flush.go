package projects

// Flushing volumes for spools of other colours than the project's.
//
// Bambu Studio works out the flushing volume of each filament change from the
// two colours when the project is made (flush_volumes_matrix) and its command
// line slices with that matrix as it is. When a print takes a filament from a
// spool of another colour (colour rule "manual", or a colour that is only
// close), the matrix is wrong for it: black printed from a "white" filament and
// white from a "black" one get the short white-to-black flush before the white,
// and the white comes out grey. So the farm writes the spools' colours into the
// project and works the matrix out again for them, as Bambu Studio does:
// measured volumes of its own data files (resources/flush next to
// bambu-studio.exe), else its formula on the two colours, plus the volume of
// the nozzle, at most 900.
//
// Ported from Bambu Studio (AGPL-3.0): src/libslic3r/FlushVolCalc.cpp,
// src/libslic3r/FlushVolPredictor.cpp, src/slic3r/Utils/ColorSpaceConvert.cpp
// (RGB2HSV) and get_min_flush_volumes in src/slic3r/GUI/Plater.cpp.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	maxFlushVolume = 900 // Bambu Studio's g_max_flush_volume
	sameColourDE   = 5.0 // Bambu Studio's is_similar_color threshold (DeltaE 2000)
)

type rgb struct{ r, g, b uint8 }

// parseRGB reads "#RRGGBB", "RRGGBB" or "RRGGBBAA" (alpha ignored).
func parseRGB(s string) (rgb, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 && len(s) != 8 {
		return rgb{}, false
	}
	v, err := strconv.ParseUint(s[:6], 16, 32)
	if err != nil {
		return rgb{}, false
	}
	return rgb{uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
}

func (c rgb) hex() string { return fmt.Sprintf("#%02X%02X%02X", c.r, c.g, c.b) }

type lab struct{ l, a, b float64 }

func rgbToLab(c rgb) lab {
	gamma := func(x float64) float64 {
		if x > 0.04045 {
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return x / 12.92
	}
	r := gamma(float64(c.r)/255) * 100
	g := gamma(float64(c.g)/255) * 100
	b := gamma(float64(c.b)/255) * 100
	x := 0.412453*r + 0.357580*g + 0.180423*b
	y := 0.212671*r + 0.715160*g + 0.072169*b
	z := 0.019334*r + 0.119193*g + 0.950227*b
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 0.137931
	}
	xn, yn, zn := f(x/95.0489), f(y/100), f(z/108.8840)
	return lab{116*yn - 16, 500 * (xn - yn), 200 * (yn - zn)}
}

// deltaE00 is the CIEDE2000 colour difference as Bambu Studio computes it.
func deltaE00(l1, l2 lab) float64 {
	deg := func(d float64) float64 { return d * math.Pi / 180 }
	pow25to7 := math.Pow(25, 7)
	c1 := math.Hypot(l1.a, l1.b)
	c2 := math.Hypot(l2.a, l2.b)
	cm7 := math.Pow((c1+c2)/2, 7)
	g := 0.5 * (1 - math.Sqrt(cm7/(cm7+pow25to7)))
	a1, a2 := (1+g)*l1.a, (1+g)*l2.a
	pc1, pc2 := math.Hypot(a1, l1.b), math.Hypot(a2, l2.b)
	hue := func(a, b float64) float64 {
		if a == 0 && b == 0 {
			return 0
		}
		h := math.Atan2(b, a)
		if h < 0 {
			h += 2 * math.Pi
		}
		return h
	}
	h1, h2 := hue(a1, l1.b), hue(a2, l2.b)
	dL := l2.l - l1.l
	dC := pc2 - pc1
	dH := 0.0
	if pc1*pc2 != 0 {
		dH = h2 - h1
		if dH < -math.Pi {
			dH += 2 * math.Pi
		} else if dH > math.Pi {
			dH -= 2 * math.Pi
		}
		dH = 2 * math.Sqrt(pc1*pc2) * math.Sin(dH/2)
	}
	lMean := (l1.l + l2.l) / 2
	cMean := (pc1 + pc2) / 2
	hSum := h1 + h2
	hMean := hSum
	if pc1*pc2 != 0 {
		switch {
		case math.Abs(h1-h2) <= math.Pi:
			hMean = hSum / 2
		case hSum < 2*math.Pi:
			hMean = (hSum + 2*math.Pi) / 2
		default:
			hMean = (hSum - 2*math.Pi) / 2
		}
	}
	t := 1 - 0.17*math.Cos(hMean-deg(30)) + 0.24*math.Cos(2*hMean) + 0.32*math.Cos(3*hMean+deg(6)) -
		0.2*math.Cos(4*hMean-deg(63))
	dTheta := deg(30) * math.Exp(-math.Pow((hMean-deg(275))/deg(25), 2))
	cm7 = math.Pow(cMean, 7)
	rc := 2 * math.Sqrt(cm7/(cm7+pow25to7))
	l50 := math.Pow(lMean-50, 2)
	sl := 1 + 0.015*l50/math.Sqrt(20+l50)
	sc := 1 + 0.045*cMean
	sh := 1 + 0.015*cMean*t
	rt := -math.Sin(2*dTheta) * rc
	return math.Sqrt(math.Pow(dL/sl, 2) + math.Pow(dC/sc, 2) + math.Pow(dH/sh, 2) + rt*(dC/sc)*(dH/sh))
}

func similarColour(a, b rgb) bool { return deltaE00(rgbToLab(a), rgbToLab(b)) <= sameColourDE }

// flushTable is one of Bambu Studio's measured colour tables.
type flushTable struct {
	colours []rgb
	volume  map[[2]rgb]float64
}

func readFlushTable(path string) (*flushTable, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	t := &flushTable{volume: map[[2]rgb]float64{}}
	line := 0
	for sc.Scan() {
		line++
		fields := strings.Fields(sc.Text())
		switch {
		case line == 2:
			for _, s := range fields {
				c, ok := parseRGB(s)
				if !ok {
					return nil, fmt.Errorf("%s: bad colour %q", path, s)
				}
				t.colours = append(t.colours, c)
			}
		case line > 3 && len(fields) == 3:
			from, ok1 := parseRGB(fields[0])
			to, ok2 := parseRGB(fields[1])
			v, err := strconv.ParseFloat(fields[2], 64)
			if !ok1 || !ok2 || err != nil {
				return nil, fmt.Errorf("%s: bad line %d", path, line)
			}
			t.volume[[2]rgb{from, to}] = v
		}
	}
	return t, sc.Err()
}

func (t *flushTable) predict(from, to rgb) (float64, bool) {
	if t == nil {
		return 0, false
	}
	near := func(c rgb) (rgb, bool) {
		for _, k := range t.colours {
			if similarColour(k, c) {
				return k, true
			}
		}
		return rgb{}, false
	}
	f, ok1 := near(from)
	d, ok2 := near(to)
	if !ok1 || !ok2 {
		return 0, false
	}
	v, ok := t.volume[[2]rgb{f, d}]
	return v, ok
}

// flushData is Bambu Studio's resources/flush folder, read once per folder.
type flushData struct {
	tables   map[int]*flushTable // by nozzle_flush_dataset
	measured map[[2]string]float64
}

var (
	flushDataMu    sync.Mutex
	flushDataCache = map[string]*flushData{}
)

func loadFlushData(dir string) *flushData {
	flushDataMu.Lock()
	defer flushDataMu.Unlock()
	if d, ok := flushDataCache[dir]; ok {
		return d
	}
	d := &flushData{tables: map[int]*flushTable{}, measured: map[[2]string]float64{}}
	for set, name := range map[int]string{0: "flush_data_standard.txt", 1: "flush_data_dual_standard.txt",
		2: "flush_data_dual_highflow.txt"} {
		if t, err := readFlushTable(filepath.Join(dir, name)); err == nil {
			d.tables[set] = t
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "flush_data_material_pair.json")); err == nil {
		var j struct {
			Pairs []struct {
				From  string   `json:"from"`
				To    string   `json:"to"`
				Purge *float64 `json:"purge"`
			} `json:"pairs"`
		}
		if json.Unmarshal(b, &j) == nil {
			for _, p := range j.Pairs {
				if p.From != "" && p.To != "" && p.Purge != nil {
					d.measured[[2]string{p.From, p.To}] = *p.Purge
				}
			}
		}
	}
	flushDataCache[dir] = d
	return d
}

func rgbToHSV(r, g, b float64) (h, s, v float64) {
	cmax := math.Max(math.Max(r, g), b)
	cmin := math.Min(math.Min(r, g), b)
	delta := cmax - cmin
	switch {
	case math.Abs(delta) < 0.001:
		h = 0
	case cmax == r:
		h = 60 * math.Mod((g-b)/delta, 6)
	case cmax == g:
		h = 60 * ((b-r)/delta + 2)
	default:
		h = 60 * ((r-g)/delta + 4)
	}
	if math.Abs(cmax) >= 0.001 {
		s = delta / cmax
	}
	return h, s, cmax
}

// luminance is rounded to a float32, as Bambu Studio returns it: white is 1.
func luminance(r, g, b float64) float64 { return float64(float32(r*0.3 + g*0.59 + b*0.11)) }

// flushByColour is Bambu Studio's calc_flush_vol_rgb.
func (d *flushData) flushByColour(from, to rgb, dataset int) float64 {
	if dataset == 0 {
		if v, ok := d.tables[0].predict(from, to); ok {
			return math.Trunc(v)
		}
	}
	fr, fg, fb := float64(from.r)/255, float64(from.g)/255, float64(from.b)/255
	tr, tg, tb := float64(to.r)/255, float64(to.g)/255, float64(to.b)/255
	h1, s1, v1 := rgbToHSV(fr, fg, fb)
	h2, s2, v2 := rgbToHSV(tr, tg, tb)
	rad := func(d float64) float64 { return d / 180 * math.Pi }
	dx := math.Cos(rad(h1))*s1*v1 - math.Cos(rad(h2))*s2*v2
	dy := math.Sin(rad(h1))*s1*v1 - math.Sin(rad(h2))*s2*v2
	hsDist := math.Min(1.2, math.Hypot(dx, dy))
	fromLumi, toLumi := luminance(fr, fg, fb), luminance(tr, tg, tb)
	var lumiFlush float64
	if toLumi >= fromLumi {
		lumiFlush = math.Pow(toLumi-fromLumi, 0.7) * 560
	} else {
		lumiFlush = (fromLumi - toLumi) * 80
		hsDist = math.Min(0.67*v2+0.33*v1, hsDist)
	}
	hsFlush := 230 * hsDist
	v := math.Sqrt(hsFlush*hsFlush + lumiFlush*lumiFlush - 2*hsFlush*lumiFlush*math.Cos(rad(120)))
	return math.Trunc(math.Max(float64(float32(v)), 60))
}

// flushVolume is Bambu Studio's FlushVolCalculator::calc_flush_vol.
func (d *flushData) flushVolume(from, to rgb, fromID, toID string, minFlush, dataset int) int {
	v, ok := 0.0, false
	if dataset != 0 {
		v, ok = d.tables[dataset].predict(from, to)
	}
	if !ok {
		v = d.flushByColour(from, to, dataset)
		// Bambu Studio compares 0-255 values with these 0-1 limits, so the
		// first holds for any colour but black and the second only for
		// (nearly) pure black: kept as it is, to give the same volumes.
		fromDark := luminance(float64(from.r), float64(from.g), float64(from.b)) > 180.0/255
		toLight := luminance(float64(to.r), float64(to.g), float64(to.b)) < 75.0/255
		if dataset != 0 && fromDark && toLight {
			v *= 1.3
		}
		v += float64(minFlush)
	}
	out := min(int(v), maxFlushVolume)
	if m, ok := d.measured[[2]string{fromID, toID}]; ok && fromID != "" && toID != "" {
		out = min(max(out, int(m)), maxFlushVolume)
	}
	return out
}

// settingList reads a list setting as strings ("nil" kept), nil when absent.
func settingList(c map[string]any, key string) []string {
	l, ok := c[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, len(l))
	for i, v := range l {
		out[i] = fmt.Sprint(v)
	}
	return out
}

func settingInt(c map[string]any, key string) int {
	switch v := c[key].(type) {
	case string:
		n, _ := strconv.Atoi(v)
		return n
	case float64:
		return int(v)
	}
	return 0
}

func listAt(l []string, i int) (string, bool) {
	if i < 0 || i >= len(l) || l[i] == "nil" || l[i] == "" {
		return "", false
	}
	return l[i], true
}

// nozzleFlush is what Bambu Studio's full config gives for logical extruder
// e (0-based): its flush data set and, per filament, the volume added to every
// flush into another colour (get_min_flush_volumes).
func nozzleFlush(c map[string]any, e, filaments int) (dataset int, minFlush []int, ok bool) {
	// The variant of the extruder ("Direct Drive Standard") picks the values
	// of the variant lists.
	ids := settingList(c, "printer_extruder_id")
	variants := settingList(c, "printer_extruder_variant")
	types := settingList(c, "extruder_type")
	volTypes := settingList(c, "nozzle_volume_type")
	want := ""
	if t, ok := listAt(types, e); ok {
		if v, ok := listAt(volTypes, e); ok {
			want = t + " " + v
		}
	}
	vi := -1
	for i, id := range ids {
		if id != strconv.Itoa(e+1) {
			continue
		}
		if vi < 0 {
			vi = i
		}
		if v, ok := listAt(variants, i); ok && v == want {
			vi = i
			break
		}
	}
	if vi < 0 {
		if len(ids) > 0 {
			return 0, nil, false
		}
		vi = e // a project without variant lists
	}
	volume, ok1 := listAt(settingList(c, "nozzle_volume"), vi)
	set, ok2 := listAt(settingList(c, "nozzle_flush_dataset"), vi)
	if !ok1 || !ok2 {
		return 0, nil, false
	}
	vol, err1 := strconv.ParseFloat(volume, 64)
	dataset, err2 := strconv.Atoi(set)
	if err1 != nil || err2 != nil {
		return 0, nil, false
	}

	level := settingInt(c, "enable_long_retraction_when_cut")
	active, _ := listAt(settingList(c, "long_retractions_when_cut"), vi)
	printerLen := 18.0
	if v, ok := listAt(settingList(c, "retraction_distances_when_cut"), vi); ok {
		printerLen, _ = strconv.ParseFloat(v, 64)
	}
	selfIdx := settingList(c, "filament_self_index")
	filVariants := settingList(c, "filament_extruder_variant")
	filFlags := settingList(c, "filament_long_retractions_when_cut")
	filLens := settingList(c, "filament_retraction_distances_when_cut")
	diameters := settingList(c, "filament_diameter")
	// Index of filament i's values for this variant in the filament variant lists.
	filIdx := func(i int) int {
		if len(selfIdx) == 0 {
			return i
		}
		first := -1
		for k, s := range selfIdx {
			if s != strconv.Itoa(i+1) {
				continue
			}
			if first < 0 {
				first = k
			}
			if v, ok := listAt(filVariants, k); ok && v == want {
				return k
			}
		}
		return first
	}
	for i := range filaments {
		retract := 0.0
		if level != 0 && active == "1" {
			retract = printerLen
		}
		k := filIdx(i)
		flag, hasFlag := listAt(filFlags, k)
		switch {
		case hasFlag && flag == "0":
			retract = 0
		case hasFlag && flag == "1" && level == 2:
			if l, ok := listAt(filLens, k); ok {
				retract, _ = strconv.ParseFloat(l, 64)
			} else {
				retract = printerLen
			}
		}
		retract = math.Trunc(retract)
		diam := 1.75
		if d, ok := listAt(diameters, i); ok {
			diam, _ = strconv.ParseFloat(d, 64)
		}
		minFlush = append(minFlush, int(vol-math.Pi*diam*diam/4*retract))
	}
	return dataset, minFlush, true
}

var (
	projColourRe = regexp.MustCompile(`"filament_colour"\s*:\s*\[[^\]]*\]`)
	projFlushRe  = regexp.MustCompile(`"flush_volumes_matrix"\s*:\s*\[[^\]]*\]`)
)

func jsonList(key string, l []string) []byte {
	q := make([]string, len(l))
	for i, v := range l {
		q[i] = strconv.Quote(v)
	}
	return []byte(strconv.Quote(key) + `: [` + strings.Join(q, ", ") + `]`)
}

// recolour writes the colours of the spools a print takes into the project
// settings (filament number, 1-based -> colour) and works the flushing
// volumes of those filaments out again with Bambu Studio's flush data in dir.
// A colour within Bambu Studio's "same colour" distance of the project's is
// left as it is, and so is everything when the settings cannot tell how to
// work the volumes out. changed lists the filaments given a new colour.
//
// all works every volume out again, also between filaments that keep their
// colour: for a project switched to another printer model, whose matrix was
// made for the nozzle of the old one (an H2S project on an A2L).
func recolour(settings []byte, colours map[int]string, dir string, all bool) (out []byte, changed []int, err error) {
	if (len(colours) == 0 && !all) || dir == "" {
		return settings, nil, nil
	}
	var c map[string]any
	if err := json.Unmarshal(settings, &c); err != nil {
		return nil, nil, fmt.Errorf("project settings: %w", err)
	}
	cols := settingList(c, "filament_colour")
	n := len(cols)
	matrix := settingList(c, "flush_volumes_matrix")
	if n == 0 || len(matrix) == 0 || len(matrix)%(n*n) != 0 {
		return settings, nil, nil
	}
	nozzles := len(matrix) / (n * n)
	now := make([]rgb, n)
	for i, s := range cols {
		var ok bool
		if now[i], ok = parseRGB(s); !ok {
			return settings, nil, nil
		}
	}
	for slot := 1; slot <= n; slot++ {
		s, given := colours[slot]
		if !given {
			continue
		}
		c, ok := parseRGB(s)
		if !ok || similarColour(c, now[slot-1]) {
			continue
		}
		now[slot-1] = c
		changed = append(changed, slot)
	}
	if len(changed) == 0 && (!all || n < 2) {
		return settings, nil, nil
	}
	data := loadFlushData(dir)
	if len(data.tables) == 0 {
		return settings, nil, nil // no Bambu Studio flush data: nothing to work it out with
	}
	ids := settingList(c, "filament_ids")
	isChanged := map[int]bool{}
	for _, s := range changed {
		isChanged[s-1] = true
	}
	for e := range nozzles {
		dataset, minFlush, ok := nozzleFlush(c, e, n)
		if !ok {
			return settings, nil, nil
		}
		for i := range n {
			for j := range n {
				if i == j || (!all && !isChanged[i] && !isChanged[j]) {
					continue
				}
				fromID, _ := listAt(ids, i)
				toID, _ := listAt(ids, j)
				v := data.flushVolume(now[i], now[j], fromID, toID, minFlush[i], dataset)
				matrix[e*n*n+i*n+j] = strconv.Itoa(v)
			}
		}
	}
	for i := range cols {
		if isChanged[i] {
			cols[i] = now[i].hex()
		}
	}
	settings = addOrReplace(settings, projColourRe, jsonList("filament_colour", cols))
	settings = addOrReplace(settings, projFlushRe, jsonList("flush_volumes_matrix", matrix))
	return settings, changed, nil
}
