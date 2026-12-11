package web

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/projects"
)

// SlicerMapKey stores which slicer slices the projects of each printer model.
const SlicerMapKey = "slicer_map"

// UsePresets turns on the slicer presets (switching projects to other printer models).
func (s *Server) UsePresets(ps *presets.Store) { s.presets = ps }

func (s *Server) presetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/presets", s.handlePresets)
	mux.HandleFunc("POST /api/presets", s.handlePresetsUpload)
	mux.HandleFunc("DELETE /api/presets", s.handlePresetsClear)
	mux.HandleFunc("GET /api/slicers", s.handleSlicers)
	mux.HandleFunc("PUT /api/slicers", s.handleSlicersSave)
}

// PresetModel is what the farm has for one of its printer models.
type PresetModel struct {
	Model   string    `json:"model"`
	Nozzles []float64 `json:"nozzles"` // nozzle sizes on the farm's printers of this model
	// Machines are the printer presets stored for this model ("" none).
	Machines  []string `json:"machines"`
	Processes int      `json:"processes"` // process presets for those printers
	Filaments int      `json:"filaments"` // filament presets for those printers
	// Ready: a printer preset for every nozzle size in use.
	Ready bool `json:"ready"`
}

// farmNozzles lists the printer models of the farm with their nozzle sizes.
func (s *Server) farmNozzles() map[string][]float64 {
	out := map[string][]float64{}
	for _, st := range s.hub.Snapshot() {
		m := groups.ModelOf(st)
		if m == "" {
			continue
		}
		key := m
		for k := range out {
			if projects.SameModel(k, m) {
				key = k
			}
		}
		list := out[key]
		for _, e := range st.Extruders {
			if e.NozzleDiameter <= 0 {
				continue
			}
			seen := false
			for _, d := range list {
				seen = seen || d == e.NozzleDiameter
			}
			if !seen {
				list = append(list, e.NozzleDiameter)
			}
		}
		out[key] = list
	}
	return out
}

// handlePresets tells what presets the farm has, for each of its printer models.
func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	if s.presets == nil {
		writeError(w, http.StatusServiceUnavailable, "presets are not available")
		return
	}
	models := []PresetModel{}
	machines := s.presets.All(presets.Machine)
	procs := s.presets.All(presets.Process)
	fils := s.presets.All(presets.Filament)
	for model, nozzles := range s.farmNozzles() {
		pm := PresetModel{Model: model, Nozzles: nozzles, Machines: []string{}}
		if pm.Nozzles == nil {
			pm.Nozzles = []float64{}
		}
		covered := map[float64]bool{}
		procNames, filNames := map[string]bool{}, map[string]bool{}
		for _, m := range machines {
			if !projects.SameModel(m.String("printer_model"), model) {
				continue
			}
			pm.Machines = append(pm.Machines, m.Name)
			for _, d := range m.List("nozzle_diameter") {
				f, _ := strconv.ParseFloat(strings.TrimSpace(d), 64)
				covered[f] = true
			}
			for _, p := range procs {
				if p.Compatible(m.Name) {
					procNames[p.Name] = true
				}
			}
			for _, f := range fils {
				if f.Compatible(m.Name) {
					filNames[f.Name] = true
				}
			}
		}
		pm.Processes, pm.Filaments = len(procNames), len(filNames)
		pm.Ready = len(pm.Machines) > 0
		for _, d := range pm.Nozzles {
			pm.Ready = pm.Ready && covered[d]
		}
		models = append(models, pm)
	}
	sortModels(models)
	writeJSON(w, http.StatusOK, map[string]any{"info": s.presets.Info(), "models": models})
}

func sortModels(list []PresetModel) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Model < list[j-1].Model; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// maxPresetUpload bounds an upload of presets (a full set of every printer,
// process and filament preset of a few printers is tens of megabytes).
const maxPresetUpload = 512 << 20

// handlePresetsUpload stores presets sent by the Orca plugin: JSON
// presets.Upload, plain or gzip (Content-Encoding: gzip).
func (s *Server) handlePresetsUpload(w http.ResponseWriter, r *http.Request) {
	if s.presets == nil {
		writeError(w, http.StatusServiceUnavailable, "presets are not available")
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, maxPresetUpload)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "gzip: "+err.Error())
			return
		}
		defer gz.Close()
		body = io.LimitReader(gz, 4*maxPresetUpload)
	}
	var u presets.Upload
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&u); err != nil {
		writeError(w, http.StatusBadRequest, "presets: "+err.Error())
		return
	}
	n, err := s.presets.Add(u)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, os.ErrPermission) {
			code = http.StatusInternalServerError
		}
		writeError(w, code, err.Error())
		return
	}
	s.log.Info("presets received", "source", u.Source, "slicer", u.Slicer, "version", u.SlicerVersion, "presets", n)
	s.resync()
	writeJSON(w, http.StatusOK, map[string]any{"stored": n, "info": s.presets.Info()})
}

func (s *Server) handlePresetsClear(w http.ResponseWriter, r *http.Request) {
	if s.presets == nil {
		writeError(w, http.StatusServiceUnavailable, "presets are not available")
		return
	}
	if err := s.presets.Clear(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.resync()
	writeJSON(w, http.StatusOK, map[string]any{"info": s.presets.Info()})
}

// resync makes the catalog look at every project again (new presets: other
// printer models may now print them).
func (s *Server) resync() {
	if s.projects != nil {
		go s.projects.SyncAll(context.Background())
	}
}

// SlicerModel is the slicer of one printer model.
type SlicerModel struct {
	Model string `json:"model"`
	// Slicer: "" (the slicer that made the project), "bambu" or "orca".
	Slicer string `json:"slicer"`
}

// handleSlicers tells the installed slicers and which one slices each printer model.
func (s *Server) handleSlicers(w http.ResponseWriter, r *http.Request) {
	if s.projects == nil {
		writeError(w, http.StatusServiceUnavailable, "projects are not available")
		return
	}
	saved := s.slicerMap(r)
	list := []SlicerModel{}
	for _, m := range s.projects.FarmModels() {
		sm := SlicerModel{Model: m}
		for k, v := range saved {
			if projects.SameModel(k, m) {
				sm.Slicer = v
			}
		}
		list = append(list, sm)
	}
	writeJSON(w, http.StatusOK, map[string]any{"installed": s.projects.Slicers(), "models": list})
}

func (s *Server) slicerMap(r *http.Request) map[string]string {
	out := map[string]string{}
	if v, err := s.store.Setting(r.Context(), SlicerMapKey); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

// handleSlicersSave stores {models: [{model, slicer}]}.
func (s *Server) handleSlicersSave(w http.ResponseWriter, r *http.Request) {
	if s.projects == nil {
		writeError(w, http.StatusServiceUnavailable, "projects are not available")
		return
	}
	var in struct {
		Models []SlicerModel `json:"models"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	m := map[string]string{}
	for _, sm := range in.Models {
		switch sm.Slicer {
		case "":
		case "bambu", "orca":
			m[sm.Model] = sm.Slicer
		default:
			writeError(w, http.StatusBadRequest, "slicer must be \"\", \"bambu\" or \"orca\"")
			return
		}
	}
	b, _ := json.Marshal(m)
	if err := s.store.SetSetting(r.Context(), SlicerMapKey, string(b)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.projects.SetSlicerMap(m)
	s.resync()
	s.handleSlicers(w, r)
}
