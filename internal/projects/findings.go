package projects

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/slicer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Finding is something wrong with a slicer project: said by the slicer, or
// seen by the farm itself (see CheckMeshes, towerFindings, wallAngleFinding).
type Finding struct {
	Code string `json:"code"` // slicer, mesh, tower, wall_angle
	// Level: "error" (it cannot be sliced) or "warning" (it can be printed).
	Level string `json:"level"`
	Text  string `json:"text"`
	// Fix names the repair the farm can do (FixProject), "" = none; FixText
	// says what it does.
	Fix     string `json:"fix,omitempty"`
	FixText string `json:"fix_text,omitempty"`
}

// The repairs (Finding.Fix).
const (
	FixTower     = "tower"
	FixMesh      = "mesh"
	FixWallAngle = "wall_angle"
)

const findingsFile = "findings.json"

// Bambu Studio's codes of a refused slicing.
const (
	codeSlicing  = -100 // any error while slicing
	codeConflict = -101 // the paths of two things on the plate cross
	codeOutside  = -104 // something is printed outside the bed
)

// notWorthSaying are the warnings of slicers a farm does nothing about: the
// kind of timelapse, and the bed temperature of PLA with a closed door (it
// comes with nearly every PLA print).
var notWorthSaying = map[string]bool{
	"not_support_traditional_timelapse":      true,
	"bed_temperature_too_high_than_filament": true,
}

var sliceWarningRe = regexp.MustCompile(`<warning msg="([^"]*)"`)

// fileWarnings are the warnings a slicer wrote into a sliced 3MF.
func fileWarnings(outs []Output) []string {
	var out []string
	for _, o := range outs {
		if !strings.HasSuffix(strings.ToLower(o.Path), ".3mf") {
			continue
		}
		zr, err := zip.OpenReader(o.Path)
		if err != nil {
			continue
		}
		for _, f := range zr.File {
			if f.Name != "Metadata/slice_info.config" {
				continue
			}
			if b, err := readZipFile(f); err == nil {
				for _, m := range sliceWarningRe.FindAllSubmatch(b, -1) {
					if s := string(m[1]); !notWorthSaying[s] && !slices.Contains(out, s) {
						out = append(out, s)
					}
				}
			}
		}
		zr.Close()
	}
	return out
}

// findIssues collects what is wrong with the project file in after a slicing
// that ended with err (nil = sliced) and the slicer's messages.
func findIssues(in string, meta Meta, err error, messages []string) []Finding {
	out := []Finding{}
	var fail *slicer.Failure
	errors.As(err, &fail)
	if fail != nil {
		messages = fail.Reasons
		if fail.Code == codeConflict || fail.Code == codeOutside {
			out = append(out, towerFindings(meta, fail.Code)...)
		}
		if len(messages) == 0 && len(out) == 0 {
			messages = []string{fail.Text}
		}
	}
	if err == nil {
		out = append(out, towerFindings(meta, 0)...)
	}
	level := "warning"
	if err != nil {
		level = "error"
	}
	if len(messages) > 0 {
		// The lines belong together ("empty layer between ...", "Object: ...").
		out = append(out, Finding{Code: "slicer", Level: level, Text: strings.Join(messages, " ")})
	}
	if fail != nil && (strings.Contains(strings.Join(fail.Reasons, " "), "negative spacing") ||
		fail.Code == codeSlicing && len(fail.Reasons) == 0) {
		if f := wallAngleFinding(in); f != nil {
			out = append(out, *f)
		}
	}
	return append(out, meshFindings(in)...)
}

func meshFindings(in string) []Finding {
	list, err := CheckMeshes(in)
	if err != nil {
		return nil // too big, or not a layout the farm reads
	}
	var out []Finding
	for _, is := range list {
		name := is.Name
		if name == "" {
			name = "object " + is.ID
		}
		f := Finding{Code: "mesh", Level: "warning"}
		switch {
		case is.Turned > 0:
			f.Text = fmt.Sprintf("the surface of %s has triangles facing the wrong way (%d edges): parts of it may be missing in the print", name, is.Turned)
		default:
			f.Text = fmt.Sprintf("the surface of %s is not closed (%d open edges): layers may come out wrong there", name, is.Open)
		}
		if is.CanFix {
			f.Fix, f.FixText = FixMesh, fmt.Sprintf("close the holes in %s (%d)", name, is.Holes)
		}
		out = append(out, f)
	}
	return out
}

// towerFindings are the wipe towers in the way (code codeConflict) or over the
// edge of the bed (codeOutside) after the slicer refused the plate. After a
// slicing that worked (0) only a tower clearly over the edge is one:
// OrcaSlicer slices that without a word.
func towerFindings(m Meta, code int) []Finding {
	level, moves := "error", edgeMoves(m, true)
	switch code {
	case codeConflict:
		moves = overlapMoves(m)
	case 0:
		level, moves = "warning", edgeMoves(m, false)
	}
	var out []Finding
	for _, mv := range moves {
		out = append(out, Finding{Code: "tower", Level: level, Text: mv.text, Fix: FixTower,
			FixText: fmt.Sprintf("move the wipe tower of plate %d to X %.0f Y %.0f", mv.plate, mv.x, mv.y)})
	}
	if len(out) == 0 && code == codeConflict {
		for _, is := range TowerIssues(m) {
			out = append(out, Finding{Code: "tower", Level: level, Text: is.Text})
		}
	}
	return out
}

type towerMove struct {
	plate int
	x, y  float64
	text  string
}

// overlapMoves is where the wipe towers go that stand on or too near the parts.
func overlapMoves(m Meta) []towerMove {
	var out []towerMove
	for _, is := range TowerIssues(m) {
		if is.Disable {
			continue
		}
		text := fmt.Sprintf("the wipe tower of plate %d is too near the parts", is.Plate)
		if is.Problem == "overlap" {
			text = fmt.Sprintf("the wipe tower of plate %d stands on the parts", is.Plate)
		}
		out = append(out, towerMove{is.Plate, is.FixX, is.FixY, text})
	}
	return out
}

// edgeMoves is where the wipe towers go that stand over the edge of the bed,
// with their brim or without.
func edgeMoves(m Meta, withBrim bool) []towerMove {
	t := m.Tower
	if t == nil || m.Bed == nil || len(m.Filaments) < 2 || t.Width <= 0 || len(t.X) == 0 || len(t.X) != len(t.Y) {
		return nil
	}
	var out []towerMove
	for _, p := range m.Plates {
		if p.Box == nil || p.Index < 1 {
			continue
		}
		i := min(p.Index, len(t.X)) - 1
		g, brim := towerGround(*t, t.X[i], t.Y[i], p.Box.MaxZ)
		if !withBrim {
			brim = 0
		}
		if g.MinX-brim >= m.Bed.MinX && g.MinY-brim >= m.Bed.MinY && g.MaxX+brim <= m.Bed.MaxX && g.MaxY+brim <= m.Bed.MaxY {
			continue
		}
		if x, y, ok := towerPlace(*m.Bed, *t, p.Outlines, t.X[i], t.Y[i], p.Box.MaxZ); ok {
			out = append(out, towerMove{p.Index, x, y, fmt.Sprintf("the wipe tower of plate %d stands over the edge of the bed", p.Index)})
		}
	}
	return out
}

// moveTowers writes the new places into the settings of a project with that
// many plates. Settings with fewer places than plates use the last one for
// the rest, so the list is filled up first: the other plates keep theirs.
func moveTowers(settings []byte, moves []towerMove, plates int) ([]byte, error) {
	var c map[string]any
	if err := json.Unmarshal(settings, &c); err != nil {
		return nil, fmt.Errorf("project settings: %w", err)
	}
	set := func(k string, val func(towerMove) float64) error {
		l, ok := c[k].([]any)
		if !ok || len(l) == 0 {
			return fmt.Errorf("the project has no %s", k)
		}
		for len(l) < plates {
			l = append(l, l[len(l)-1])
		}
		for _, mv := range moves {
			if mv.plate > len(l) {
				return fmt.Errorf("the project has no plate %d", mv.plate)
			}
			l[mv.plate-1] = strconv.FormatFloat(val(mv), 'f', -1, 64)
		}
		c[k] = l
		return nil
	}
	if err := set("wipe_tower_x", func(m towerMove) float64 { return m.x }); err != nil {
		return nil, err
	}
	if err := set("wipe_tower_y", func(m towerMove) float64 { return m.y }); err != nil {
		return nil, err
	}
	return json.MarshalIndent(c, "", "    ")
}

// The Arachne walls of Bambu Studio 2.9 and OrcaSlicer 2.3 end with "Flow::
// spacing() produced negative spacing" on a corner about as sharp as the wall
// transition angle allows. Seen on a triangle (60 degrees): 55 and more
// failed, 52 and less sliced; the slicers' default is 10.
const (
	wallAngleRisky = 52.0
	wallAngleSafe  = "45"
)

var (
	arachneRe      = regexp.MustCompile(`"wall_generator"\s*:\s*"arachne"`)
	wallAngleRe    = regexp.MustCompile(`("wall_transition_angle"\s*:\s*")([0-9.]+)(")`)
	objWallAngleRe = regexp.MustCompile(`(key="wall_transition_angle" value=")([0-9.]+)(")`)
)

func wallAngleFinding(in string) *Finding {
	zr, err := zip.OpenReader(in)
	if err != nil {
		return nil
	}
	defer zr.Close()
	arachne, angle := false, 0.0
	for _, f := range zr.File {
		re := wallAngleRe
		switch f.Name {
		case "Metadata/project_settings.config":
		case "Metadata/model_settings.config":
			re = objWallAngleRe
		default:
			continue
		}
		b, err := readZipFile(f)
		if err != nil {
			return nil
		}
		arachne = arachne || arachneRe.Match(b)
		for _, m := range re.FindAllSubmatch(b, -1) {
			v, _ := strconv.ParseFloat(string(m[2]), 64)
			angle = max(angle, v)
		}
	}
	if !arachne || angle <= wallAngleRisky {
		return nil
	}
	return &Finding{Code: "wall_angle", Level: "error", Fix: FixWallAngle,
		Text:    fmt.Sprintf("the wall transition angle is %.0f degrees: with Arachne walls the slicer can fail on sharp corners", angle),
		FixText: "set the wall transition angle to " + wallAngleSafe + " degrees"}
}

func lowerWallAngle(b []byte, re *regexp.Regexp) []byte {
	return re.ReplaceAllFunc(b, func(s []byte) []byte {
		m := re.FindSubmatch(s)
		if v, _ := strconv.ParseFloat(string(m[2]), 64); v <= wallAngleRisky {
			return s
		}
		return []byte(string(m[1]) + wallAngleSafe + string(m[3]))
	})
}

// repairProject writes a copy of the slicer project in to out with the
// repairs named in fixes; everything else is copied as it is.
func repairProject(in, out string, fixes []string) error {
	var moves []towerMove
	plates := 0
	if slices.Contains(fixes, FixTower) {
		meta, _ := Read(in)
		for _, p := range meta.Plates {
			plates = max(plates, p.Index)
		}
		moves = overlapMoves(meta)
		for _, mv := range edgeMoves(meta, true) {
			if !slices.ContainsFunc(moves, func(o towerMove) bool { return o.plate == mv.plate }) {
				moves = append(moves, mv)
			}
		}
		if len(moves) == 0 {
			return fmt.Errorf("no better place for the wipe tower was found")
		}
	}
	fill := map[string]map[string][][3]int32{}
	if slices.Contains(fixes, FixMesh) {
		list, err := CheckMeshes(in)
		if err != nil {
			return err
		}
		for _, is := range list {
			if is.CanFix {
				if fill[is.File] == nil {
					fill[is.File] = map[string][][3]int32{}
				}
				fill[is.File][is.ID] = is.fill
			}
		}
	}
	angle := slices.Contains(fixes, FixWallAngle)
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
	err = func() error {
		for _, f := range zr.File {
			settings := f.Name == "Metadata/project_settings.config" && (len(moves) > 0 || angle)
			model := f.Name == "Metadata/model_settings.config" && angle
			holes := fill[f.Name]
			if !settings && !model && len(holes) == 0 {
				if err := zw.Copy(f); err != nil {
					return err
				}
				continue
			}
			fw, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
			if err != nil {
				return err
			}
			if len(holes) > 0 {
				rc, err := f.Open()
				if err != nil {
					return err
				}
				err = closeHoles(rc, fw, holes)
				rc.Close()
				if err != nil {
					return err
				}
				continue
			}
			b, err := readZipFile(f)
			if err != nil {
				return err
			}
			if angle && settings {
				b = lowerWallAngle(b, wallAngleRe)
			} else if angle {
				b = lowerWallAngle(b, objWallAngleRe)
			}
			if settings && len(moves) > 0 {
				if b, err = moveTowers(b, moves, plates); err != nil {
					return err
				}
			}
			if _, err := fw.Write(b); err != nil {
				return err
			}
		}
		return zw.Close()
	}()
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(out)
	}
	return err
}

func readFindings(dir string) ([]Finding, bool) {
	b, err := os.ReadFile(filepath.Join(dir, findingsFile))
	var out []Finding
	if err != nil || json.Unmarshal(b, &out) != nil {
		return nil, false
	}
	return out, true
}

func writeFindings(dir string, list []Finding) {
	if list == nil {
		list = []Finding{}
	}
	b, _ := json.Marshal(list)
	_ = os.WriteFile(filepath.Join(dir, findingsFile), b, 0o644)
}

// checkOne looks for problems of a project sliced before the farm did so.
func (m *Manager) checkOne(ctx context.Context, j sliceJob) {
	p, err := m.store.GetProject(ctx, j.projectID)
	if err != nil {
		return
	}
	f, full, err := m.FilePath(ctx, p, j.fileID)
	if err != nil {
		return
	}
	_, outs, _ := m.Estimate(f, "")
	if len(outs) == 0 {
		return // sliced again meanwhile
	}
	list := findIssues(full, MetaOf(f), nil, fileWarnings(outs))
	m.setSlice(sliceKey{file: f.ID}, f.ModTime, func(s *SliceState) {
		if s.State == "done" {
			s.Findings = list
			writeFindings(m.cacheDir(p, f.ID, ""), list)
		}
	})
}

// Errors of FixProject.
var (
	ErrNothingToFix = errors.New("the farm knows no repair for this file")
	ErrBeingSliced  = errors.New("the file is being sliced: wait until it is done")
)

// FixProject repairs a slicer project in the background: the repairs are made
// in a copy, the copy is sliced, and only when that works it takes the place
// of the file in the project, so that every later print uses it. fixes are the
// repairs to make (Finding.Fix), none = all the farm offers.
func (m *Manager) FixProject(ctx context.Context, p *store.Project, fileID int64, fixes []string) error {
	if m.slicing == nil {
		return fmt.Errorf("slicing is off")
	}
	f, _, err := m.FilePath(ctx, p, fileID)
	if err != nil {
		return err
	}
	s := m.slicing
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state[sliceKey{file: f.ID}]
	if st == nil || !st.source.Equal(f.ModTime) || st.Fixing || (st.State != "done" && st.State != "failed") {
		return ErrBeingSliced
	}
	var do []string
	for _, fd := range st.Findings {
		if fd.Fix != "" && !slices.Contains(do, fd.Fix) && (len(fixes) == 0 || slices.Contains(fixes, fd.Fix)) {
			do = append(do, fd.Fix)
		}
	}
	if len(do) == 0 {
		return ErrNothingToFix
	}
	select {
	case s.queue <- sliceJob{projectID: p.ID, fileID: f.ID, path: f.Path, fixes: do}:
		st.Fixing, st.FixError = true, ""
		return nil
	default:
		return fmt.Errorf("too many files waiting to be sliced")
	}
}

// fixOne does the work of FixProject.
func (m *Manager) fixOne(ctx context.Context, j sliceJob) {
	p, err := m.store.GetProject(ctx, j.projectID)
	if err != nil {
		return
	}
	f, full, err := m.FilePath(ctx, p, j.fileID)
	if err != nil {
		return
	}
	fail := func(err error) {
		m.log.Warn("project not repaired", "project", p.Code, "file", f.Path, "fixes", j.fixes, "err", err)
		m.setSlice(sliceKey{file: f.ID}, f.ModTime, func(s *SliceState) { s.Fixing, s.FixError = false, err.Error() })
	}
	rel := path.Join(farmDir, "fix", fmt.Sprintf("%d_%d", f.ID, time.Now().UnixNano()), path.Base(f.Path))
	tmp := filepath.Join(m.Dir(p), filepath.FromSlash(rel))
	defer os.RemoveAll(filepath.Dir(tmp))
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		fail(err)
		return
	}
	if err := repairProject(full, tmp, j.fixes); err != nil {
		fail(err)
		return
	}
	fixed := f
	fixed.Path = rel
	meta, _ := Read(tmp)
	fixed.Meta, _ = json.Marshal(meta)
	work, outs, res, _, err := m.slice(ctx, p, fixed, "fix", m.backgroundChanges(p, f, ""))
	defer os.RemoveAll(work)
	if err != nil {
		fail(fmt.Errorf("the repaired project cannot be sliced, the file was not changed: %w", err))
		return
	}
	left := findIssues(tmp, meta, nil, append(res.Messages, fileWarnings(outs)...))
	for _, fd := range left {
		if fd.Fix != "" && slices.Contains(j.fixes, fd.Fix) {
			fail(fmt.Errorf("the repair did not help, the file was not changed: %s", fd.Text))
			return
		}
	}
	if info, err := os.Stat(full); err != nil || !info.ModTime().Equal(f.ModTime) {
		m.log.Info("project changed during its repair: repair dropped", "project", p.Code, "file", f.Path)
		return
	}
	_ = os.WriteFile(filepath.Join(work, slicerFile), []byte(res.Slicer), 0o644)
	writeFindings(work, left)
	// What was just sliced is the estimate of the repaired file. It goes into
	// the cache before the file changes: a page open on the project would have
	// it sliced again otherwise. The other printer models are sliced again.
	dir := m.cacheDir(p, f.ID, "")
	_ = os.RemoveAll(dir)
	_ = os.MkdirAll(filepath.Dir(dir), 0o755)
	if err := os.Rename(work, dir); err != nil {
		m.log.Warn("slicing of the repaired project not kept", "project", p.Code, "err", err)
	}
	if _, err := m.place(ctx, p, tmp, f.Path, true); err != nil {
		m.forgetSlice(p, f.ID) // the cache is not of the file that stays
		fail(err)
		return
	}
	m.log.Info("project repaired", "project", p.Code, "file", f.Path, "fixes", j.fixes)
	if _, err := m.Sync(ctx, p); err != nil {
		m.log.Warn("project not read after its repair", "project", p.Code, "err", err)
	}
}
