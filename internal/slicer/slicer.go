// Package slicer slices slicer projects (3MF) with the slicers installed on the
// server computer, in their command-line mode:
//
//	Bambu Studio:  bambu-studio --slice 0 --export-3mf out.gcode.3mf --outputdir dir in.3mf
//	OrcaSlicer:    orca-slicer --slice 0 --outputdir dir in.3mf   (plate_N.gcode)
//
// Bambu Studio projects give a .gcode.3mf for Bambu printers; projects from
// Creality Print or OrcaSlicer give plain G-code (Moonraker printers print
// .gcode). Creality Print itself has no command-line slicing; OrcaSlicer reads
// its projects.
package slicer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Paths of the slicer programs; empty = not installed.
type Paths struct {
	BambuStudio string `json:"bambu_studio"`
	OrcaSlicer  string `json:"orca_slicer"`
}

// Detect fills empty paths with the usual install locations when they exist.
func Detect(p Paths) Paths {
	if runtime.GOOS != "windows" {
		return p
	}
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	find := func(cur string, candidates ...string) string {
		if cur != "" {
			return cur
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
		return ""
	}
	p.BambuStudio = find(p.BambuStudio, filepath.Join(pf, "Bambu Studio", "bambu-studio.exe"))
	p.OrcaSlicer = find(p.OrcaSlicer, filepath.Join(pf, "OrcaSlicer", "orca-slicer.exe"))
	return p
}

// Output is one sliced file.
type Output struct {
	Path  string // file in the output folder
	Plate int    // 0 = all plates in one file (.gcode.3mf)
}

// Result of one slicing run.
type Result struct {
	Slicer  string
	Outputs []Output
	Log     string // the slicer's messages (end of)
	Took    time.Duration
	// Messages is what the slicer said about the plates, also when it sliced them.
	Messages []string
}

// ErrNoSlicer is returned when the slicer for a project is not installed.
var ErrNoSlicer = errors.New("no slicer installed for this project")

// ForApp picks the slicer for a project written by app ("BambuStudio-02.09...",
// "OrcaSlicer 2.3", "CrealityPrint-7.0..."): "bambu" or "orca".
func ForApp(app string) string {
	a := strings.ToLower(app)
	if strings.Contains(a, "bambustudio") || strings.Contains(a, "bambu studio") {
		return "bambu"
	}
	return "orca"
}

// Slice slices every plate of the project in into outDir (created, must be
// empty) with the slicer kind ("bambu" or "orca", see ForApp). base names the
// outputs: base.gcode.3mf with every plate (Bambu Studio, and OrcaSlicer when
// sliced3MF is set: Bambu printers print sliced 3MF files) or base.gcode /
// base_plateN.gcode (OrcaSlicer for other printers).
func Slice(ctx context.Context, paths Paths, kind, in, outDir, base string, sliced3MF bool) (Result, error) {
	return SlicePlate(ctx, paths, kind, in, outDir, base, sliced3MF, 0)
}

// SlicePlate is Slice for one plate (from 1) of the project; 0 = every plate.
func SlicePlate(ctx context.Context, paths Paths, kind, in, outDir, base string, sliced3MF bool, plate int) (Result, error) {
	if kind != "bambu" {
		kind = "orca"
	}
	if kind == "bambu" {
		sliced3MF = true
	}
	args := []string{"--slice", strconv.Itoa(plate)}
	if sliced3MF {
		args = append(args, "--export-3mf", base+".gcode.3mf")
	}
	res, err := run(ctx, paths, kind, in, outDir, args)
	if err != nil {
		return res, err
	}

	if sliced3MF {
		f := filepath.Join(outDir, base+".gcode.3mf")
		if _, err := os.Stat(f); err != nil {
			return res, fmt.Errorf("the slicer made no file (%s)", lastLine(res.Log))
		}
		res.Outputs = []Output{{Path: f}}
		return res, nil
	}
	// Orca: plate_N.gcode per plate.
	entries, _ := os.ReadDir(outDir)
	var plates []int
	for _, e := range entries {
		if m := plateRe.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			plates = append(plates, n)
		}
	}
	sort.Ints(plates)
	if len(plates) == 0 {
		return res, fmt.Errorf("the slicer made no G-code (%s)", lastLine(res.Log))
	}
	for _, n := range plates {
		name := base + ".gcode"
		if len(plates) > 1 {
			name = fmt.Sprintf("%s_plate%d.gcode", base, n)
		}
		from, to := filepath.Join(outDir, fmt.Sprintf("plate_%d.gcode", n)), filepath.Join(outDir, name)
		if err := os.Rename(from, to); err != nil {
			return res, err
		}
		res.Outputs = append(res.Outputs, Output{Path: to, Plate: n})
	}
	return res, nil
}

// Arrange lays out the objects of the project in on its plates anew and
// writes the project with the new places as outDir/name. Objects that do not
// fit on the first plate go to further ones.
func Arrange(ctx context.Context, paths Paths, kind, in, outDir, name string) (Result, error) {
	if kind != "bambu" {
		kind = "orca"
	}
	res, err := run(ctx, paths, kind, in, outDir, []string{"--arrange", "1", "--export-3mf", name})
	if err != nil {
		return res, err
	}
	if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
		return res, fmt.Errorf("the slicer made no file (%s)", lastLine(res.Log))
	}
	return res, nil
}

// run starts the slicer kind on the project in with args, its files going to
// outDir (created).
func run(ctx context.Context, paths Paths, kind, in, outDir string, args []string) (Result, error) {
	exe := paths.OrcaSlicer
	if kind == "bambu" {
		exe = paths.BambuStudio
	}
	res := Result{Slicer: kind}
	if exe == "" {
		return res, fmt.Errorf("%w (%s)", ErrNoSlicer, map[string]string{"bambu": "Bambu Studio", "orca": "OrcaSlicer"}[kind])
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return res, err
	}
	if kind == "orca" {
		// Projects saved by a newer Bambu Studio are read too.
		args = append(args, "--allow-newer-file")
	}
	args = append(args, "--outputdir", outDir, in)

	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = outDir
	start := time.Now()
	out, err := cmd.CombinedOutput()
	res.Took = time.Since(start)
	res.Log = tail(string(out), 4000)
	if ctx.Err() != nil {
		return res, fmt.Errorf("slicing took too long: %w", ctx.Err())
	}
	// result.json (Bambu Studio) tells success or the reason.
	rep, ok := readReport(outDir)
	res.Messages = rep.messages()
	if ok && rep.ReturnCode != 0 {
		return res, &Failure{Code: rep.ReturnCode, Text: rep.ErrorString, Reasons: res.Messages}
	}
	if err != nil {
		if code := int(int32(cmd.ProcessState.ExitCode())); kind == "orca" && code < 0 && code > -1000 {
			return res, &Failure{Code: code, Text: orcaText(code), Reasons: consoleReasons(res.Log)}
		}
		return res, fmt.Errorf("slicer: %w", err)
	}
	return res, nil
}

var plateRe = regexp.MustCompile(`^plate_(\d+)\.gcode$`)

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return "no message"
}
