package web

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/intake"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// UseIntake turns on receiving projects from other programs.
func (s *Server) UseIntake(in *intake.Service) { s.intake = in }

func (s *Server) intakeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/intake", s.handleIntakeInfo)
	mux.HandleFunc("POST /api/intake", s.handleIntake)
	mux.HandleFunc("GET /api/intake/settings", s.handleIntakeSettings)
	mux.HandleFunc("PUT /api/intake/settings", s.handleIntakeSettings)
	mux.HandleFunc("GET /api/intake/pack.zip", s.handleIntakePack)
}

func (s *Server) intakeReady(w http.ResponseWriter) bool {
	if s.intake == nil || s.projects == nil {
		writeError(w, http.StatusServiceUnavailable, "receiving projects is not available")
		return false
	}
	return true
}

// IntakeProduct is a catalog product as a sender sees it.
type IntakeProduct struct {
	ID       int64    `json:"id"`
	Code     string   `json:"code"`
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Variants []string `json:"variants"`
	Models   []string `json:"models"` // printer models with a slicer project
}

// handleIntakeInfo tells a sender what the farm has: printer models,
// categories and the catalog products with their variants.
func (s *Server) handleIntakeInfo(w http.ResponseWriter, r *http.Request) {
	if !s.intakeReady(w) {
		return
	}
	ctx := r.Context()
	models := []string{}
	seen := map[string]bool{}
	for _, st := range s.hub.Snapshot() {
		if m := groups.ModelOf(st); m != "" && !seen[strings.ToLower(m)] {
			seen[strings.ToLower(m)] = true
			models = append(models, m)
		}
	}
	sort.Strings(models)
	cats, err := s.store.ListCategories(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	catName := map[int64]string{}
	catNames := []string{}
	for _, c := range cats {
		catName[c.ID] = c.Name
		catNames = append(catNames, c.Name)
	}
	list, err := s.store.ListProjects(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	files, err := s.store.ProjectFiles(ctx, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	products := []IntakeProduct{}
	index := map[int64]int{}
	for _, p := range list {
		if p.Kind != store.ProjectPermanent {
			continue
		}
		index[p.ID] = len(products)
		products = append(products, IntakeProduct{ID: p.ID, Code: p.Code, Name: p.Name, Category: catName[p.CategoryID],
			Variants: []string{}, Models: []string{}})
	}
	for _, f := range files {
		i, ok := index[f.ProjectID]
		if !ok || f.Kind != projects.FileSlicer {
			continue
		}
		ip := &products[i]
		if v := projects.VariantOf(f.Path); v != "" && !contains(ip.Variants, v) {
			ip.Variants = append(ip.Variants, v)
		}
		if m := projects.PrinterModel(f); m != "" && !contains(ip.Models, m) {
			ip.Models = append(ip.Models, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"api_version":    intake.APIVersion,
		"printer_models": models,
		"categories":     catNames,
		"products":       products,
	})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// handleIntake receives a multipart request: "meta" (JSON, intake.Meta), one
// or more "file" parts (3MF) and an optional "preview" picture.
func (s *Server) handleIntake(w http.ResponseWriter, r *http.Request) {
	if !s.intakeReady(w) {
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeIntakeError(w, &intake.Error{Code: intake.CodeBadRequest, Message: "need a multipart/form-data request with meta and file parts"})
		return
	}
	tmp, err := os.MkdirTemp("", "farm-intake-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer os.RemoveAll(tmp)

	var meta intake.Meta
	haveMeta := false
	var files []intake.Upload
	var preview *intake.Upload
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeIntakeError(w, &intake.Error{Code: intake.CodeBadRequest, Message: "broken upload: " + err.Error()})
			return
		}
		switch part.FormName() {
		case "meta":
			dec := json.NewDecoder(io.LimitReader(part, 1<<20))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&meta); err != nil {
				part.Close()
				writeIntakeError(w, &intake.Error{Code: intake.CodeBadRequest, Message: "meta: " + err.Error()})
				return
			}
			haveMeta = true
		case "file", "preview":
			if part.FileName() == "" {
				break
			}
			u, err := intake.Copy(tmp, part.FileName(), part)
			if err != nil {
				part.Close()
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if part.FormName() == "preview" {
				preview = &u
			} else {
				files = append(files, u)
			}
		}
		part.Close()
	}
	if !haveMeta {
		writeIntakeError(w, &intake.Error{Code: intake.CodeBadRequest, Message: "the meta part (JSON) is missing"})
		return
	}
	res, err := s.intake.Receive(r.Context(), meta, files, preview)
	if err != nil {
		writeIntakeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeIntakeError(w http.ResponseWriter, err error) {
	var e *intake.Error
	if !errors.As(err, &e) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "server", "error": err.Error()})
		return
	}
	code := http.StatusBadRequest
	if e.Code == intake.CodeExists {
		code = http.StatusConflict
	}
	writeJSON(w, code, e)
}

// handleIntakeSettings reads or changes {keep_days} for one-off products.
func (s *Server) handleIntakeSettings(w http.ResponseWriter, r *http.Request) {
	if !s.intakeReady(w) {
		return
	}
	if r.Method == http.MethodPut {
		var in struct {
			KeepDays int `json:"keep_days"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			writeError(w, http.StatusBadRequest, "need {keep_days}")
			return
		}
		if err := s.intake.SetKeepDays(r.Context(), in.KeepDays); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"keep_days": s.intake.KeepDays(r.Context()),
		"api_version": intake.APIVersion})
}

// handleIntakePack serves the knowledge pack for sending programs as a zip:
// farm-intake/SKILL.md, REFERENCE.md and the Python client.
func (s *Server) handleIntakePack(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="farm-intake-skill.zip"`)
	zw := zip.NewWriter(w)
	err := fs.WalkDir(intake.Pack, "pack", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := intake.Pack.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := zw.Create("farm-intake/" + strings.TrimPrefix(p, "pack/"))
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	})
	if err != nil {
		s.log.Error("intake pack", "err", err)
	}
	_ = zw.Close()
}
