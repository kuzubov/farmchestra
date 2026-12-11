// Package plates knows the build plate types, which plate is on each printer
// and how to find out: set by a person, read by the printer from the plate's
// marker (Bambu H2: the toolhead camera reads it at the start of a print, and
// on request), or guessed from the colour of the plate in the chamber camera.
package plates

import "strings"

// Type is one kind of build plate.
type Type struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Slicer is the plate's name in Bambu Studio / OrcaSlicer projects
	// (curr_bed_type); Aliases are other spellings seen in files.
	Slicer  string   `json:"slicer"`
	Aliases []string `json:"-"`
	// Key is the Bambu name: bed_type of the print command, and the prefix of
	// the filament temperatures for this plate in a project ("<key>_temp").
	Key string `json:"key"`
	// Codes are the marker codes Bambu printers read from this plate.
	Codes []string `json:"codes,omitempty"`
	// Blue plates are told from the others by the chamber camera.
	Blue bool `json:"blue"`
	// Common plates are offered first.
	Common bool `json:"common"`
}

// Types are the known plate types. Codes verified on an H2D (2026-12-04):
// P0101 Textured PEI, P0301 Cool Plate SuperTack.
var Types = []Type{
	{ID: "textured_pei", Name: "Textured PEI Plate", Slicer: "Textured PEI Plate", Key: "textured_plate",
		Codes: []string{"P0101"}, Common: true},
	{ID: "supertack", Name: "Cool Plate SuperTack", Slicer: "Supertack Plate", Aliases: []string{"Cool Plate (SuperTack)", "SuperTack Plate"},
		Key: "supertack_plate", Codes: []string{"P0301"}, Blue: true, Common: true},
	// Cool plates are blue (Bambu) or turquoise (Creality K2): set by hand, the
	// camera keeps it (it tells only the colour).
	{ID: "cool", Name: "Cool Plate", Slicer: "Cool Plate", Key: "cool_plate", Blue: true},
	{ID: "textured_cool", Name: "Textured Cool Plate", Slicer: "Textured Cool Plate", Key: "textured_cool_plate"},
	{ID: "engineering", Name: "Engineering Plate", Slicer: "Engineering Plate", Key: "eng_plate"},
	{ID: "high_temp", Name: "High Temp Plate (smooth PEI)", Slicer: "High Temp Plate", Key: "hot_plate"},
}

// Get returns the plate type with this id.
func Get(id string) (Type, bool) {
	for _, t := range Types {
		if t.ID == id {
			return t, true
		}
	}
	return Type{}, false
}

// BySlicer returns the plate type of a slicer's plate name (curr_bed_type).
func BySlicer(name string) (Type, bool) {
	n := norm(name)
	if n == "" {
		return Type{}, false
	}
	for _, t := range Types {
		if norm(t.Slicer) == n {
			return t, true
		}
		for _, a := range t.Aliases {
			if norm(a) == n {
				return t, true
			}
		}
	}
	return Type{}, false
}

// ByCode returns the plate type of a marker code the printer read.
func ByCode(code string) (Type, bool) {
	for _, t := range Types {
		for _, c := range t.Codes {
			if strings.EqualFold(c, code) {
				return t, true
			}
		}
	}
	return Type{}, false
}

// Name is the plate type's name, or the id when unknown.
func Name(id string) string {
	if t, ok := Get(id); ok {
		return t.Name
	}
	return id
}

func norm(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.NewReplacer(" ", "", "_", "", "-", "", "(", "", ")", "").Replace(s)
}
