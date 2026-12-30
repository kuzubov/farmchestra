package slicer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Failure is a slicing the slicer refused, with what it said about it.
type Failure struct {
	Code int
	Text string // the slicer's general words for the code
	// Reasons are its own messages about this project: Bambu Studio's
	// warning_message in result.json, OrcaSlicer's lines on the console.
	Reasons []string
}

func (f *Failure) Error() string {
	text := f.Text
	if len(f.Reasons) > 0 {
		text = strings.Join(f.Reasons, "; ")
	}
	return fmt.Sprintf("slicer: %s (code %d)", strings.TrimSpace(text), f.Code)
}

// orcaText is what an exit code of OrcaSlicer means: it uses Bambu Studio's
// codes but writes no text for them.
func orcaText(code int) string {
	switch code {
	case -50:
		return "a plate is empty or has no object fully inside it"
	case -101:
		return "the paths of two things on the plate cross"
	case -104:
		return "something is printed outside the bed"
	}
	return "OrcaSlicer gave no reason"
}

// report is the part of result.json (Bambu Studio's command line) read here.
type report struct {
	ReturnCode  int    `json:"return_code"`
	ErrorString string `json:"error_string"`
	Plates      []struct {
		ID      int    `json:"id"`
		Warning string `json:"warning_message"`
	} `json:"sliced_plates"`
}

func readReport(dir string) (report, bool) {
	var r report
	b, err := os.ReadFile(filepath.Join(dir, "result.json"))
	return r, err == nil && json.Unmarshal(b, &r) == nil
}

// messages are the slicer's messages about the plates, each once.
func (r report) messages() []string {
	var out []string
	for _, p := range r.Plates {
		out = append(out, lines(p.Warning)...)
	}
	return unique(out)
}

// consoleReasons picks what OrcaSlicer says about a project out of its
// console output: not its notes on settings and its closing line.
func consoleReasons(log string) []string {
	var out []string
	for _, l := range lines(log) {
		if strings.Contains(l, " is not valid, using ") || strings.Contains(l, "run found error") ||
			strings.HasPrefix(l, "[") || strings.HasPrefix(l, "warning:") {
			continue
		}
		out = append(out, l)
	}
	out = unique(out)
	if len(out) > 6 {
		out = out[len(out)-6:]
	}
	return out
}

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func unique(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range l {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
