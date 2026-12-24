package projects

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/slicer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Automatic layout: a slicer project that holds one product on one plate is
// put on the plate several times. The farm writes the copies into the project
// and the slicer lays them out; the copies fit when all of them stay on the
// first plate. How many fit is found once for every printer model (Layout).

const (
	maxLayoutCopies  = 60  // most copies tried
	maxLayoutObjects = 250 // most objects tried on a plate
	layoutVersion    = 1   // a stored Layout of another version is made again
)

// ErrNoRoom is returned when the copies asked for do not fit on the plate.
var ErrNoRoom = errors.New("the copies do not fit on the plate")

// Layout is how many copies of a project fit on the plate of a printer model,
// and what one copy and the full plate take.
type Layout struct {
	State string `json:"state"`           // queued, working, done, cannot
	Error string `json:"error,omitempty"` // why it cannot, or why only one copy fits
	Max   int    `json:"max,omitempty"`   // copies on a full plate (1 = its own layout)
	// Slicer estimates: one copy (the project's own layout) and the full plate.
	TimeS1     int     `json:"time_s1,omitempty"`
	WeightG1   float64 `json:"weight_g1,omitempty"`
	TimeSMax   int     `json:"time_s_max,omitempty"`
	WeightGMax float64 `json:"weight_g_max,omitempty"`

	Slicer  string    `json:"slicer,omitempty"`
	Source  time.Time `json:"source"` // the project version this is for
	Stamp   time.Time `json:"stamp"`  // the presets (switched projects)
	Version int       `json:"version"`
}

// Time is the slicer's time in seconds for n copies on the plate: a print has
// a fixed part and takes about as long for each copy.
func (l Layout) Time(n int) int {
	return int(math.Round(between(float64(l.TimeS1), float64(l.TimeSMax), n, l.Max)))
}

// Weight is the filament in grams for n copies on the plate.
func (l Layout) Weight(n int) float64 { return between(l.WeightG1, l.WeightGMax, n, l.Max) }

func between(one, full float64, n, most int) float64 {
	if n <= 1 || most <= 1 {
		return one
	}
	return one + (full-one)*float64(n-1)/float64(most-1)
}

// Layout tells how many copies of a project fit on the plate of a printer
// model, and starts finding it out when that is not known yet.
func (m *Manager) Layout(p *store.Project, f store.ProjectFile, model string) Layout {
	s := m.slicing
	if s == nil {
		return Layout{State: "cannot", Error: "slicing is off"}
	}
	if err := oneProduct(MetaOf(f)); err != nil {
		return Layout{State: "cannot", Error: err.Error()}
	}
	key := sliceKey{file: f.ID}
	kind, stamp := m.SlicerFor(MetaOf(f).App, PrinterModel(f)), time.Time{}
	if model != "" && !SameModel(PrinterModel(f), model) {
		key.model, kind, stamp = squash(model), m.switchSlicer(model), m.presetStamp()
	} else {
		model = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := func(l *Layout) bool {
		return l.Version == layoutVersion && l.Slicer == kind && l.Source.Equal(f.ModTime) && l.Stamp.Equal(stamp)
	}
	if l := s.layouts[key]; l != nil && current(l) {
		return *l
	}
	var kept Layout
	if b, err := os.ReadFile(m.layoutFile(p, key)); err == nil && json.Unmarshal(b, &kept) == nil && current(&kept) {
		s.layouts[key] = &kept
		return kept
	}
	l := &Layout{State: "queued", Slicer: kind, Source: f.ModTime, Stamp: stamp, Version: layoutVersion}
	select {
	case s.queue <- sliceJob{projectID: p.ID, fileID: f.ID, path: f.Path, model: model, layout: true}:
		s.layouts[key] = l
	default: // asked again on the next look
	}
	return *l
}

// layoutFile keeps a Layout next to the slicing caches of the project.
func (m *Manager) layoutFile(p *store.Project, key sliceKey) string {
	return filepath.Join(m.Dir(p), farmDir, "cache", fmt.Sprintf("%d-layout-%s.json", key.file, key.model))
}

// oneProduct checks that a project can be laid out by the farm: everything on
// one plate, printed layer by layer.
func oneProduct(meta Meta) error {
	if len(meta.Plates) != 1 {
		return fmt.Errorf("the project has %d plates: only a project with one plate can be laid out by the farm", len(meta.Plates))
	}
	return nil
}

// layoutOne finds how many copies of a project fit.
func (m *Manager) layoutOne(ctx context.Context, j sliceJob) {
	p, err := m.store.GetProject(ctx, j.projectID)
	if err != nil {
		return
	}
	f, _, err := m.FilePath(ctx, p, j.fileID)
	if err != nil {
		return
	}
	s, key := m.slicing, sliceKey{j.fileID, squash(j.model)}
	s.mu.Lock()
	l := s.layouts[key]
	if l == nil || !l.Source.Equal(f.ModTime) {
		s.mu.Unlock()
		return // the project changed: asked again on the next look
	}
	l.State = "working"
	res := *l
	s.mu.Unlock()

	start := time.Now()
	err = m.findLayout(ctx, p, f, j.model, &res)
	if ctx.Err() != nil {
		s.mu.Lock()
		delete(s.layouts, key)
		s.mu.Unlock()
		return
	}
	res.State = "done"
	if err != nil {
		res.State, res.Error = "cannot", err.Error()
	}
	m.log.Info("layout", "project", p.Code, "file", f.Path, "for", j.model, "copies", res.Max, "err", res.Error,
		"took", time.Since(start).Round(time.Millisecond))
	s.mu.Lock()
	if s.layouts[key] == l {
		s.layouts[key] = &res
	}
	s.mu.Unlock()
	if err == nil { // a failure is tried again after a restart
		b, _ := json.Marshal(res)
		file := m.layoutFile(p, key)
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, b, 0o644); err != nil {
			m.log.Warn("layout not kept", "file", file, "err", err)
		}
	}
}

func (m *Manager) findLayout(ctx context.Context, p *store.Project, f store.ProjectFile, model string, l *Layout) error {
	st, _, one := m.Estimate(f, model)
	if st == nil || st.State != "done" || one == nil {
		if st != nil && st.Error != "" {
			return fmt.Errorf("the project could not be sliced: %s", st.Error)
		}
		return ErrNotSliced
	}
	l.Max, l.TimeS1, l.WeightG1 = 1, one.TimeS, one.WeightG
	l.TimeSMax, l.WeightGMax = l.TimeS1, l.WeightG1

	ch := m.backgroundChanges(p, f, model)
	if ch.Switch != nil && !ch.Switch.OK() {
		return errors.New(ch.Switch.Text)
	}
	dir := filepath.Join(m.Dir(p), farmDir, "layout")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, "")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if mix := MetaOf(f).Mix; mix != nil {
		return m.mixLayout(ctx, p, f, mix, ch, tmp, l)
	}
	in := filepath.Join(tmp, "in.3mf")
	if err := Prepare(filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)), in, ch); err != nil {
		return err
	}
	items := len(MetaOf(f).Plates[0].Objects)
	most := maxLayoutCopies
	if items > 0 {
		most = max(1, min(most, maxLayoutObjects/items))
	}
	n, err := mostCopies(most, func(n int) (bool, int, error) {
		return m.arrangeCopies(ctx, l.Slicer, in, filepath.Join(tmp, "out.3mf"), n, nil)
	})
	if err != nil {
		return err
	}
	// The full plate is sliced: its time, and the proof that it prints. A
	// plate the slicer refuses gets a copy less.
	for tries := 0; n > 1 && tries < 4; tries, n = tries+1, n-1 {
		ch.Copies = n
		work, _, res, _, err := m.slice(ctx, p, f, "layout", ch)
		if err == nil {
			_, full, rerr := readOutputs(work, f)
			if rerr == nil {
				l.Max, l.TimeSMax, l.WeightGMax, l.Error = n, full.TimeS, full.WeightG, ""
			}
			_ = os.RemoveAll(work)
			return rerr
		}
		_ = os.RemoveAll(work)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.log.Info("layout: the slicer refused the full plate", "project", p.Code, "copies", n, "err", err, "log", res.Log)
		l.Error = err.Error()
	}
	return nil
}

// mostCopies finds the most copies that fit, at most limit; one always does
// (the project's own layout). try lays out n copies and tells whether they
// fit and, when not, how many whole copies the first plate took.
func mostCopies(limit int, try func(n int) (bool, int, error)) (int, error) {
	fits, over := 1, limit+1 // fits: known to fit; over: known not to (or past the limit)
	next, stepped := 4, false
	for over-fits > 1 {
		next = min(max(next, fits+1), over-1)
		ok, took, err := try(next)
		if err != nil {
			return 0, err
		}
		switch {
		case !ok:
			over, next, stepped = next, took, false
		case over == limit+1:
			fits, next = next, next*2
		case !stepped: // the guess was good: likely the most
			fits, next, stepped = next, next+1, true
		default:
			fits, next = next, (next+over)/2
		}
	}
	return fits, nil
}

var (
	instanceRe   = regexp.MustCompile(`(?s)[ \t]*<model_instance>.*?</model_instance>[ \t]*\r?\n?`)
	instObjectRe = regexp.MustCompile(`key="object_id" value="([^"]*)"`)
	itemObjectRe = regexp.MustCompile(`\bobjectid="([^"]*)"`)
	instNumberRe = regexp.MustCompile(`(key="instance_id" value=")(\d+)(")`)
	identifyRe   = regexp.MustCompile(`(key="identify_id" value=")(\d+)(")`)
	itemUUIDRe   = regexp.MustCompile(`(p:UUID=")[^"]*(")`)
)

// copyBuild repeats every placed object of a project n times: the build items
// of the main model and the instances of its plate in model_settings.
func copyBuild(model, settings []byte, n int) ([]byte, []byte, error) {
	return copyObjects(model, settings, func(string) int { return n })
}

// copyKinds is copyBuild for a project of several kinds: counts are the
// products of each; the objects of a kind with none are left out.
func copyKinds(model, settings []byte, counts []int) ([]byte, []byte, error) {
	kind := map[string]int{} // object id -> its kind
	for _, m := range configObjectRe.FindAllSubmatch(settings, -1) {
		if name := objectNameRe.FindSubmatch(m[0]); name != nil {
			kind[string(m[1])] = kindOfName(string(name[2]))
		}
	}
	bad := false
	model, settings, err := copyObjects(model, settings, func(id string) int {
		k := kind[id]
		if k < 1 || k > len(counts) {
			bad = true
			return 0
		}
		return counts[k-1]
	})
	if err == nil && bad {
		err = fmt.Errorf("the project does not tell which kind an object belongs to")
	}
	return model, settings, err
}

// copyObjects puts every placed object as many times on the plate as times
// tells for its id.
func copyObjects(model, settings []byte, times func(id string) int) ([]byte, []byte, error) {
	items := buildItemRe.FindAll(model, -1)
	instances := instanceRe.FindAll(settings, -1)
	if len(items) == 0 || len(items) != len(instances) {
		return nil, nil, fmt.Errorf("%d objects placed, %d of them on the plate", len(items), len(instances))
	}
	end := strings.LastIndex(string(model), "</build>")
	if end < 0 || !strings.HasSuffix(strings.TrimSpace(string(items[0])), "/>") {
		return nil, nil, fmt.Errorf("the project is written in a way the farm does not know")
	}
	count := map[string]int{} // instances of each object
	ident := 0
	for _, in := range instances {
		if m := instObjectRe.FindSubmatch(in); m != nil {
			count[string(m[1])]++
		}
		if m := identifyRe.FindSubmatch(in); m != nil {
			v, _ := strconv.Atoi(string(m[2]))
			ident = max(ident, v)
		}
	}
	n := 0 // the most copies of an object
	of := func(b []byte, re *regexp.Regexp) (int, bool) {
		m := re.FindSubmatch(b)
		if m == nil {
			return 0, false
		}
		return times(string(m[1])), true
	}
	drop := false
	for _, it := range items {
		c, ok := of(it, itemObjectRe)
		if !ok {
			return nil, nil, fmt.Errorf("the project is written in a way the farm does not know")
		}
		n, drop = max(n, c), drop || c < 1
	}
	if n < 1 {
		return nil, nil, fmt.Errorf("nothing is left to print")
	}
	var addItems, addInstances strings.Builder
	for k := 1; k < n; k++ {
		for _, it := range items {
			if c, _ := of(it, itemObjectRe); k >= c {
				continue
			}
			addItems.WriteString("  ")
			addItems.Write(itemUUIDRe.ReplaceAll(it, []byte("${1}"+newUUID()+"${2}")))
			addItems.WriteString("\n")
		}
		for _, in := range instances {
			obj := instObjectRe.FindSubmatch(in)
			num := instNumberRe.FindSubmatch(in)
			if obj == nil || num == nil {
				return nil, nil, fmt.Errorf("the project is written in a way the farm does not know")
			}
			if k >= times(string(obj[1])) {
				continue
			}
			v, _ := strconv.Atoi(string(num[2]))
			ident++
			b := instNumberRe.ReplaceAll(in, []byte("${1}"+strconv.Itoa(v+k*count[string(obj[1])])+"${3}"))
			addInstances.Write(identifyRe.ReplaceAll(b, []byte("${1}"+strconv.Itoa(ident)+"${3}")))
		}
	}
	last := instanceRe.FindAllIndex(settings, -1)[len(instances)-1][1]
	model = []byte(string(model[:end]) + addItems.String() + string(model[end:]))
	settings = []byte(string(settings[:last]) + addInstances.String() + string(settings[last:]))
	if drop {
		model = buildItemRe.ReplaceAllFunc(model, func(b []byte) []byte {
			if c, _ := of(b, itemObjectRe); c < 1 {
				return nil
			}
			return b
		})
		settings = instanceRe.ReplaceAllFunc(settings, func(b []byte) []byte {
			if c, ok := of(b, instObjectRe); ok && c < 1 {
				return nil
			}
			return b
		})
	}
	return model, settings, nil
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// arrangeCopies writes the project in, repeated n times and laid out by the
// slicer kind, to out. fits tells whether everything is on one plate; when it
// is not, first is how many whole copies the fullest plate took. counts, for a
// project of several kinds, are the products of each kind instead of n.
func (m *Manager) arrangeCopies(ctx context.Context, kind, in, out string, n int, counts []int) (fits bool, first int, err error) {
	src, err := readParts(in)
	if err != nil {
		return false, 0, err
	}
	var c map[string]any
	if err := json.Unmarshal(src.settings, &c); err != nil {
		return false, 0, fmt.Errorf("project settings: %w", err)
	}
	if s, _ := c["print_sequence"].(string); strings.Contains(s, "object") {
		return false, 0, fmt.Errorf("the project prints object by object: only layer by layer can be laid out by the farm")
	}
	var model, plates []byte
	if len(counts) > 0 {
		n = 1
		model, plates, err = copyKinds(src.model, src.plates, counts)
	} else {
		model, plates, err = copyBuild(src.model, src.plates, n)
	}
	if err != nil {
		return false, 0, err
	}
	// Where one nozzle does not reach the whole bed (H2D) the slicer would lay
	// objects out where it then refuses to print them: it gets a bed as large
	// as the part both nozzles reach, and the layout is moved there after.
	bed, area := bedOf(c), Box{}
	settings := src.settings
	if areas := nozzleAreas(texts(c["extruder_printable_area"])); areas != nil && bed != nil {
		var ok bool
		if area, ok = commonArea(areas); !ok {
			return false, 0, fmt.Errorf("the nozzles reach no common part of the bed")
		}
		size := rectText(area.W(), area.H())
		c["printable_area"] = toAny(size)
		each := make([]string, len(areas))
		for i := range each {
			each[i] = strings.Join(size, ",")
		}
		c["extruder_printable_area"] = toAny(each)
		if settings, err = json.MarshalIndent(c, "", "    "); err != nil {
			return false, 0, err
		}
	}
	dir := out + "_arrange"
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, 0, err
	}
	many := filepath.Join(dir, "copies.3mf")
	if err := rewriteZip(in, many, map[string][]byte{settingsFile: settings, mainModel: model, platesFile: plates}); err != nil {
		return false, 0, err
	}
	if _, err := slicer.Arrange(ctx, m.slicing.paths, kind, many, dir, "laid.3mf"); err != nil {
		return false, 0, err
	}
	laid := filepath.Join(dir, "laid.3mf")
	got, err := readParts(laid)
	if err != nil {
		return false, 0, err
	}
	want := len(buildItemRe.FindAll(model, -1))
	on, _, _ := plateMap(got.plates)
	perPlate := map[int]int{}
	most := 0
	for _, pl := range on {
		perPlate[pl]++
		most = max(most, perPlate[pl])
	}
	if perPlate[1] != want {
		return false, most / (want / n), nil
	}
	if src.layerGcode && !got.layerGcode {
		return false, 0, fmt.Errorf("the project has colour changes or pauses at layers, which the slicer loses in a new layout")
	}
	// The project's own settings stay; the slicer only moved the wipe tower.
	var laidSet, own map[string]any
	if err := json.Unmarshal(got.settings, &laidSet); err != nil {
		return false, 0, fmt.Errorf("arranged settings: %w", err)
	}
	if err := json.Unmarshal(src.settings, &own); err != nil {
		return false, 0, err
	}
	for _, k := range []string{"wipe_tower_x", "wipe_tower_y"} {
		if v, ok := laidSet[k]; ok {
			own[k] = v
		}
	}
	final, err := json.MarshalIndent(own, "", "    ")
	if err != nil {
		return false, 0, err
	}
	change := map[string][]byte{settingsFile: final}
	if src.mix != nil { // the slicer does not keep it
		change[mixFile] = src.mix
	}
	if area.MinX != 0 || area.MinY != 0 {
		change[mainModel] = shiftLayout(got.model, got.plates, *bed, *bed, area.MinX, area.MinY)
		if change[settingsFile], err = shiftSettingsTowers(final, area.MinX, area.MinY, *bed); err != nil {
			return false, 0, err
		}
	}
	return true, n, rewriteZip(laid, out, change)
}

// checkCopies makes sure that the print files hold every copy, on one plate.
func checkCopies(outs []Output, f store.ProjectFile, n int, counts []int) error {
	if len(outs) != 1 || len(outs[0].Meta.GcodePlates) > 1 {
		return ErrNoRoom
	}
	meta := MetaOf(f)
	if outs[0].Plate != 0 || len(meta.Plates) != 1 || len(outs[0].Meta.Plates) != 1 {
		return nil // G-code: every object was on its plate
	}
	got, want := len(outs[0].Meta.Plates[0].Objects), n*len(meta.Plates[0].Objects)
	if len(counts) > 0 && meta.Mix != nil {
		want = meta.Mix.Objects(counts)
	}
	if got > 0 && want > 0 && got < want {
		return fmt.Errorf("the slicer left out %d of %d objects", want-got, want)
	}
	return nil
}

const (
	settingsFile = "Metadata/project_settings.config"
	platesFile   = "Metadata/model_settings.config"
)

// projectParts are the files of a slicer project a new layout changes.
type projectParts struct {
	model, settings, plates []byte
	mix                     []byte // the kinds of a combined project (mixFile)
	layerGcode              bool   // has colour changes or pauses at layers
}

func readParts(file string) (projectParts, error) {
	var p projectParts
	zr, err := zip.OpenReader(file)
	if err != nil {
		return p, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		var b []byte
		switch f.Name {
		case mainModel, settingsFile, platesFile, mixFile, "Metadata/custom_gcode_per_layer.xml":
			if b, err = readZipFile(f); err != nil {
				return p, err
			}
		}
		switch f.Name {
		case mainModel:
			p.model = b
		case settingsFile:
			p.settings = b
		case platesFile:
			p.plates = b
		case mixFile:
			p.mix = b
		case "Metadata/custom_gcode_per_layer.xml":
			p.layerGcode = strings.Contains(string(b), "<layer ")
		}
	}
	if p.model == nil || p.settings == nil || p.plates == nil {
		return p, fmt.Errorf("the project has no plate to lay out")
	}
	return p, nil
}

// rewriteZip copies a zip with some files changed or added.
func rewriteZip(in, out string, change map[string][]byte) error {
	zr, err := zip.OpenReader(in)
	if err != nil {
		return err
	}
	defer zr.Close()
	w, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	have := map[string]bool{}
	for _, f := range zr.File {
		have[f.Name] = true
		b, ok := change[f.Name]
		if !ok {
			if err = zw.Copy(f); err != nil {
				break
			}
			continue
		}
		h := zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified}
		fw, cerr := zw.CreateHeader(&h)
		if cerr == nil {
			_, cerr = fw.Write(b)
		}
		if err = cerr; err != nil {
			break
		}
	}
	for name, b := range change {
		if have[name] || err != nil {
			continue
		}
		fw, cerr := zw.Create(name)
		if cerr == nil {
			_, cerr = fw.Write(b)
		}
		err = cerr
	}
	if err == nil {
		err = zw.Close()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	return err
}

func texts(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// rectText is a printable_area of a bed w x h from the origin.
func rectText(w, h float64) []string {
	x, y := strconv.FormatFloat(w, 'f', -1, 64), strconv.FormatFloat(h, 'f', -1, 64)
	return []string{"0x0", x + "x0", x + "x" + y, "0x" + y}
}
