// Package presets keeps the slicer presets (printer, process, filament) the
// farm needs to switch a slicer project to another printer model. They come
// from OrcaSlicer itself: the "Send to farm" plugin reads them from the
// running slicer and uploads them fully resolved ("flattened": every setting,
// no "inherits"), because the slicer's own system presets are packed in a
// format the farm cannot read.
//
// The presets are kept in one file, <data>/presets/orca.json. An upload adds
// presets and replaces the ones of the same type and name.
package presets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Preset types.
const (
	Machine  = "machine"
	Process  = "process"
	Filament = "filament"
)

// Preset is one flattened preset: every setting with its value as in a slicer
// project's project_settings.config (a string, or a list of strings).
type Preset struct {
	Type   string                     `json:"type"`
	Name   string                     `json:"name"`
	User   bool                       `json:"user,omitempty"` // the person's own preset (not a system one)
	Config map[string]json.RawMessage `json:"config"`
	At     time.Time                  `json:"at"` // when it was uploaded
}

// String is a setting as one string ("" when missing; a list gives its first value).
func (p Preset) String(key string) string {
	v, ok := p.Config[key]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	var l []string
	if json.Unmarshal(v, &l) == nil && len(l) > 0 {
		return l[0]
	}
	return ""
}

// List is a setting as a list of strings (a single string gives one item).
func (p Preset) List(key string) []string {
	v, ok := p.Config[key]
	if !ok {
		return nil
	}
	var l []string
	if json.Unmarshal(v, &l) == nil {
		return l
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return []string{s}
	}
	return nil
}

// Float is a setting as a number (0 when missing).
func (p Preset) Float(key string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(p.String(key)), 64)
	return f
}

// Compatible tells whether the preset may be used with a printer preset:
// listed in compatible_printers, or that list is empty.
func (p Preset) Compatible(machine string) bool {
	list := p.List("compatible_printers")
	if len(list) == 0 {
		return true
	}
	for _, m := range list {
		if m == machine {
			return true
		}
	}
	return false
}

// Upload is what a sender (the Orca plugin) sends.
type Upload struct {
	Source        string      `json:"source"`         // the sending program
	Slicer        string      `json:"slicer"`         // "OrcaSlicer"
	SlicerVersion string      `json:"slicer_version"` // e.g. "2.5.3"
	Presets       []UploadSet `json:"presets"`
}

// UploadSet is one preset in an upload.
type UploadSet struct {
	Type   string                     `json:"type"`
	Name   string                     `json:"name"`
	User   bool                       `json:"user"`
	Config map[string]json.RawMessage `json:"config"`
}

// Info sums up the stored presets.
type Info struct {
	Source        string    `json:"source,omitempty"`
	Slicer        string    `json:"slicer,omitempty"`
	SlicerVersion string    `json:"slicer_version,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitzero"`
	Machines      int       `json:"machines"`
	Processes     int       `json:"processes"`
	Filaments     int       `json:"filaments"`
}

// file is the stored form.
type file struct {
	Info
	Presets []Preset `json:"presets"`
}

// Store keeps the presets in memory and on disk.
type Store struct {
	path string

	mu      sync.RWMutex
	info    Info
	presets map[string]Preset // by type + "\x00" + name
}

// Open loads the stored presets (none when the file is missing).
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "orca.json"), presets: map[string]Preset{}}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return s, fmt.Errorf("presets file %s: %w", s.path, err)
	}
	s.info = f.Info
	for _, p := range f.Presets {
		s.presets[key(p.Type, p.Name)] = p
	}
	return s, nil
}

func key(typ, name string) string { return typ + "\x00" + name }

// Errors of an upload.
var (
	ErrEmpty = errors.New("no presets sent")
)

// Add stores the presets of an upload, replacing those of the same type and
// name, and returns how many were stored.
func (s *Store) Add(u Upload) (int, error) {
	if len(u.Presets) == 0 {
		return 0, ErrEmpty
	}
	now := time.Now().UTC()
	var add []Preset
	for i, in := range u.Presets {
		p := Preset{Type: in.Type, Name: strings.TrimSpace(in.Name), User: in.User, Config: in.Config, At: now}
		if p.Type == "" {
			p.Type = p.String("type")
		}
		if p.Type == "printer" {
			p.Type = Machine
		}
		if p.Name == "" {
			p.Name = p.String("name")
		}
		switch {
		case p.Type != Machine && p.Type != Process && p.Type != Filament:
			return 0, fmt.Errorf("preset %d (%s): type must be machine, process or filament", i+1, p.Name)
		case p.Name == "":
			return 0, fmt.Errorf("preset %d: no name", i+1)
		case len(p.Config) == 0:
			return 0, fmt.Errorf("preset %q: no settings", p.Name)
		case p.Type == Machine && (p.String("printer_model") == "" || len(p.List("nozzle_diameter")) == 0 ||
			len(p.List("printable_area")) == 0):
			return 0, fmt.Errorf("printer preset %q: printer_model, nozzle_diameter and printable_area are needed", p.Name)
		case p.String("inherits") != "":
			return 0, fmt.Errorf("preset %q still inherits %q: send it flattened (every setting, no inherits)", p.Name, p.String("inherits"))
		}
		for k, v := range p.Config {
			if !json.Valid(v) || !stringOrList(v) {
				return 0, fmt.Errorf("preset %q: setting %s must be a string or a list of strings", p.Name, k)
			}
		}
		add = append(add, p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range add {
		s.presets[key(p.Type, p.Name)] = p
	}
	s.info.Source, s.info.Slicer, s.info.SlicerVersion, s.info.UpdatedAt = u.Source, u.Slicer, u.SlicerVersion, now
	if err := s.save(); err != nil {
		return 0, err
	}
	return len(add), nil
}

func stringOrList(v json.RawMessage) bool {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return true
	}
	var l []string
	return json.Unmarshal(v, &l) == nil
}

// Clear forgets every preset.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presets = map[string]Preset{}
	s.info = Info{UpdatedAt: time.Now().UTC()}
	return s.save()
}

// save writes the file; called with s.mu held.
func (s *Store) save() error {
	f := file{Info: s.info}
	for _, p := range s.presets {
		f.Presets = append(f.Presets, p)
	}
	sort.Slice(f.Presets, func(i, j int) bool {
		if f.Presets[i].Type != f.Presets[j].Type {
			return f.Presets[i].Type < f.Presets[j].Type
		}
		return f.Presets[i].Name < f.Presets[j].Name
	})
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Info sums up what is stored.
func (s *Store) Info() Info {
	s.mu.RLock()
	defer s.mu.RUnlock()
	in := s.info
	in.Machines, in.Processes, in.Filaments = 0, 0, 0
	for _, p := range s.presets {
		switch p.Type {
		case Machine:
			in.Machines++
		case Process:
			in.Processes++
		case Filament:
			in.Filaments++
		}
	}
	return in
}

// Stamp changes whenever the presets change (projects switched with older
// presets are made again).
func (s *Store) Stamp() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.info.UpdatedAt
}

// All lists the presets of a type, sorted by name.
func (s *Store) All(typ string) []Preset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Preset
	for _, p := range s.presets {
		if p.Type == typ {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
