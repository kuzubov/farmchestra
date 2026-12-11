package projects

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Several filaments of a project can go to one spool: a design in two colours
// printed in one (a person has one spool of the material, or the task prints
// in one colour). Sliced as it is, the print still changes filament at every
// colour boundary: the printer cuts, purges and reloads the same spool, and the
// slicer builds a prime tower. So before slicing the farm gives every part,
// height range and feature of a merged filament the filament it merges into.
// Painted colours are dropped only when every filament becomes one; painted
// projects merged in part keep their paint (the printer then changes to the
// same spool, which Bambu printers skip).

var (
	// <metadata key="extruder" value="2"/> on objects and parts, and the
	// feature filaments of an object ("support_filament", "outer_wall_filament_id").
	mergeMetaRe = regexp.MustCompile(`(<metadata key="(?:extruder|support_filament|support_interface_filament|wipe_tower_filament|[a-z_]+_filament_id)" value=")(\d+)("\s*/>)`)
	// The same feature keys in the project settings.
	mergeJSONRe = regexp.MustCompile(`("(?:support_filament|support_interface_filament|wipe_tower_filament|[a-z_]+_filament_id)"\s*:\s*")(\d+)(")`)
	// Height range modifiers: <option opt_key="extruder">2</option>.
	mergeRangeRe = regexp.MustCompile(`(<option opt_key="(?:extruder|support_filament|support_interface_filament|wipe_tower_filament|[a-z_]+_filament_id)">)(\d+)(</option>)`)
	paintRe      = regexp.MustCompile(` paint_color="[^"]*"`)
)

const layerRanges = "Metadata/layer_config_ranges.xml"

// remapNumbers rewrites the filament numbers re finds (group 2) with merge.
func remapNumbers(b []byte, re *regexp.Regexp, merge map[int]int) []byte {
	return re.ReplaceAllFunc(b, func(m []byte) []byte {
		g := re.FindSubmatch(m)
		n, err := strconv.Atoi(string(g[2]))
		to, ok := merge[n]
		if err != nil || !ok {
			return m
		}
		return []byte(string(g[1]) + strconv.Itoa(to) + string(g[3]))
	})
}

// filamentCount is the number of filaments of a project's settings.
func filamentCount(settings []byte) int {
	var c struct {
		Colours []string `json:"filament_colour"`
	}
	_ = json.Unmarshal(settings, &c)
	return len(c.Colours)
}

// mergesAll tells whether merge leaves one filament of n.
func mergesAll(merge map[int]int, n int) bool {
	left := map[int]bool{}
	for i := 1; i <= n; i++ {
		to, ok := merge[i]
		if !ok {
			to = i
		}
		left[to] = true
	}
	return n > 0 && len(left) == 1
}

// isObjectModel tells whether a file of the 3MF holds meshes (paint lives there).
func isObjectModel(name string) bool {
	return strings.HasPrefix(name, "3D/") && strings.HasSuffix(name, ".model")
}

// stripPaint removes painted colours from a mesh file.
func stripPaint(b []byte) []byte {
	if !bytes.Contains(b, []byte("paint_color=")) {
		return b
	}
	return paintRe.ReplaceAll(b, nil)
}
