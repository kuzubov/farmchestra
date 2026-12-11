package presets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// A Bambu Lab printer tells which filament a slot holds by its filament id
// (tray_info_idx, e.g. GFA19), the same id the slicer's system filament
// presets carry (filament_id). Bambu Studio keeps its system presets as plain
// JSON files next to the program; the "@base" preset of each filament holds
// the id, the presets for each printer inherit it and are named after it
// ("Bambu PLA Pure @base" -> "Bambu PLA Pure @BBL H2S").

// FilamentIDs reads the filament ids of Bambu Studio's system presets: id ->
// preset name without its "@..." part ("GFA19" -> "Bambu PLA Pure"). exe is
// bambu-studio.exe; nil when nothing is found there.
func FilamentIDs(exe string) map[string]string {
	if exe == "" {
		return nil
	}
	dir := filepath.Join(filepath.Dir(exe), "resources", "profiles", "BBL", "filament")
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var p struct {
			Name       string `json:"name"`
			FilamentID string `json:"filament_id"`
		}
		if json.Unmarshal(b, &p) != nil || p.FilamentID == "" {
			continue
		}
		name, ok := strings.CutSuffix(p.Name, " @base")
		if !ok {
			continue
		}
		if _, seen := out[p.FilamentID]; !seen {
			out[p.FilamentID] = strings.TrimSpace(name)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SystemFilament is what Bambu Studio's system presets say about one filament id.
type SystemFilament struct {
	ID        string `json:"id"`         // filament id, e.g. GFA19
	Name      string `json:"name"`       // e.g. "Bambu PLA Pure"
	Type      string `json:"type"`       // e.g. PLA
	NozzleMin int    `json:"nozzle_min"` // nozzle temperature range, degrees C
	NozzleMax int    `json:"nozzle_max"`
}

// SystemFilaments reads the filament ids of Bambu Studio's system presets with their
// type and nozzle temperature range, following each "@base" preset's
// "inherits" chain for values it does not set itself. exe is bambu-studio.exe;
// nil when nothing is found there.
func SystemFilaments(exe string) map[string]SystemFilament {
	if exe == "" {
		return nil
	}
	dir := filepath.Join(filepath.Dir(exe), "resources", "profiles", "BBL", "filament")
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	docs := map[string]map[string]any{} // preset name -> settings
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc map[string]any
		if json.Unmarshal(b, &doc) != nil {
			continue
		}
		if name, _ := doc["name"].(string); name != "" {
			docs[name] = doc
		}
	}
	// value follows the inherits chain from preset name to the first one that sets key.
	value := func(name, key string) string {
		for i := 0; i < 8 && name != ""; i++ {
			doc, ok := docs[name]
			if !ok {
				return ""
			}
			switch v := doc[key].(type) {
			case string:
				return v
			case []any:
				if len(v) > 0 {
					if s, ok := v[0].(string); ok {
						return s
					}
				}
			}
			name, _ = doc["inherits"].(string)
		}
		return ""
	}
	names := make([]string, 0, len(docs))
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)
	out := map[string]SystemFilament{}
	for _, name := range names {
		doc := docs[name]
		id, _ := doc["filament_id"].(string)
		base, ok := strings.CutSuffix(name, " @base")
		if id == "" || !ok {
			continue
		}
		if _, seen := out[id]; seen {
			continue
		}
		f := SystemFilament{ID: id, Name: strings.TrimSpace(base), Type: value(name, "filament_type")}
		f.NozzleMin, _ = strconv.Atoi(value(name, "nozzle_temperature_range_low"))
		f.NozzleMax, _ = strconv.Atoi(value(name, "nozzle_temperature_range_high"))
		out[id] = f
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
