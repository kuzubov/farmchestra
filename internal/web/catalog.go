package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// --- product categories ---

func (s *Server) handleCategories(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListCategories(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type nameRequest struct {
	Name string `json:"name"`
}

func categoryStatus(err error) int {
	switch {
	case errors.Is(err, store.ErrCategoryNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrCategoryName), errors.Is(err, store.ErrCategoryTaken):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func (s *Server) handleCreateCategory(w http.ResponseWriter, r *http.Request) {
	var req nameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "need {name}")
		return
	}
	c, err := s.store.CreateCategory(r.Context(), req.Name)
	if err != nil {
		writeError(w, categoryStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleRenameCategory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req nameRequest
	if err != nil || json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, http.StatusBadRequest, "need {name}")
		return
	}
	if err := s.store.RenameCategory(r.Context(), id, req.Name); err != nil {
		writeError(w, categoryStatus(err), err.Error())
		return
	}
	s.handleCategories(w, r)
}

// handleDeleteCategory removes a category; its products are left without one.
func (s *Server) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "category not found")
		return
	}
	if err := s.store.DeleteCategory(r.Context(), id); err != nil {
		writeError(w, categoryStatus(err), err.Error())
		return
	}
	s.handleCategories(w, r)
}

// handleOrderCategories sets the order: {"ids": [3, 1, 2]}.
func (s *Server) handleOrderCategories(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "need {ids}")
		return
	}
	if err := s.store.OrderCategories(r.Context(), req.IDs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.handleCategories(w, r)
}

// --- product variants ---

func variantStatus(err error) int {
	switch {
	case errors.Is(err, projects.ErrVariantNotFound):
		return http.StatusNotFound
	case errors.Is(err, projects.ErrVariantName), errors.Is(err, projects.ErrVariantExists):
		return http.StatusBadRequest
	}
	return http.StatusConflict
}

func (s *Server) handleCreateVariant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var req nameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "need {name}")
		return
	}
	if _, err := s.projects.CreateVariant(r.Context(), p, req.Name); err != nil {
		writeError(w, variantStatus(err), err.Error())
		return
	}
	s.writeProjectDetail(w, r, p)
}

// variantBusy reports whether a print file of the variant is printing now.
func (s *Server) variantBusy(r *http.Request, p *store.Project, name string) (bool, error) {
	jobs, err := s.store.ProjectRunJobs(r.Context(), p.ID)
	if err != nil {
		return false, err
	}
	files, err := s.store.ProjectFiles(r.Context(), p.ID)
	if err != nil {
		return false, err
	}
	inVariant := map[int64]bool{}
	for _, f := range files {
		if projects.VariantOf(f.Path) == name {
			inVariant[f.ID] = true
		}
	}
	for _, j := range jobs {
		if j.Result == "" && inVariant[j.FileID] {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) handleRenameVariant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var req nameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "need {name}")
		return
	}
	from := r.PathValue("name")
	if busy, err := s.variantBusy(r, p, from); err != nil || busy {
		writeError(w, http.StatusConflict, "a file of this variant is printing now: rename it after the print")
		return
	}
	if _, err := s.projects.RenameVariant(r.Context(), p, from, req.Name); err != nil {
		writeError(w, variantStatus(err), err.Error())
		return
	}
	s.writeProjectDetail(w, r, p)
}

func (s *Server) handleDeleteVariant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if busy, err := s.variantBusy(r, p, name); err != nil || busy {
		writeError(w, http.StatusConflict, "a file of this variant is printing now: delete it after the print")
		return
	}
	if err := s.projects.DeleteVariant(r.Context(), p, name); err != nil {
		writeError(w, variantStatus(err), err.Error())
		return
	}
	s.log.Info("project variant deleted", "project", p.Code, "variant", name)
	s.writeProjectDetail(w, r, p)
}

// handleVariantSettings stores the farm's settings of a variant
// (?variant=<name>, empty = the main variant): {lock_model}.
func (s *Server) handleVariantSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var vs projects.VariantSettings
	if err := json.NewDecoder(r.Body).Decode(&vs); err != nil {
		writeError(w, http.StatusBadRequest, "need {lock_model}")
		return
	}
	if err := s.projects.SetVariantSettings(r.Context(), p, r.URL.Query().Get("variant"), vs); err != nil {
		writeError(w, variantStatus(err), err.Error())
		return
	}
	s.writeProjectDetail(w, r, p)
}
