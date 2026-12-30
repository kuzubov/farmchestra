package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// UseProjects turns on the print project catalog.
func (s *Server) UseProjects(m *projects.Manager) { s.projects = m }

func (s *Server) projectRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects", s.handleProjects)
	mux.HandleFunc("GET /api/projects/tags", s.handleProjectTags)
	mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	mux.HandleFunc("GET /api/projects/{id}", s.handleProject)
	mux.HandleFunc("PATCH /api/projects/{id}", s.handleUpdateProject)
	mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	mux.HandleFunc("POST /api/projects/{id}/files", s.handleUploadProjectFiles)
	mux.HandleFunc("GET /api/projects/{id}/files/{fid}", s.handleProjectFile)
	mux.HandleFunc("GET /api/projects/{id}/files/{fid}/thumb", s.handleProjectThumb)
	mux.HandleFunc("DELETE /api/projects/{id}/files/{fid}", s.handleDeleteProjectFile)
	mux.HandleFunc("POST /api/projects/{id}/open", s.handleOpenProject)
	mux.HandleFunc("POST /api/projects/{id}/files/{fid}/slice", s.handleReslice)
	mux.HandleFunc("POST /api/projects/{id}/files/{fid}/fix", s.handleFixProject)
	mux.HandleFunc("POST /api/projects/{id}/variants", s.handleCreateVariant)
	mux.HandleFunc("PUT /api/projects/{id}/variants/{name}", s.handleRenameVariant)
	mux.HandleFunc("DELETE /api/projects/{id}/variants/{name}", s.handleDeleteVariant)
	mux.HandleFunc("PUT /api/projects/{id}/variant-settings", s.handleVariantSettings)
	mux.HandleFunc("GET /api/categories", s.handleCategories)
	mux.HandleFunc("POST /api/categories", s.handleCreateCategory)
	mux.HandleFunc("PUT /api/categories/order", s.handleOrderCategories)
	mux.HandleFunc("PUT /api/categories/{id}", s.handleRenameCategory)
	mux.HandleFunc("DELETE /api/categories/{id}", s.handleDeleteCategory)
}

// ProjectSummary is a project in the catalog list.
type ProjectSummary struct {
	store.Project
	Cover  int64          `json:"cover,omitempty"` // file id of the preview picture
	Counts map[string]int `json:"counts"`          // files by kind
	Models []string       `json:"models"`          // printer models with a print file
	// Variants counts the named variants that have files.
	Variants int `json:"variants"`
	// DeleteAt is when the farm deletes a one-off product by itself; left out
	// for others and while a task of it is open.
	DeleteAt time.Time `json:"delete_at,omitzero"`
}

func (s *Server) project(w http.ResponseWriter, r *http.Request) (*store.Project, bool) {
	if s.projects == nil {
		writeError(w, http.StatusNotFound, "projects are not available")
		return nil, false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "project not found")
		return nil, false
	}
	p, err := s.store.GetProject(r.Context(), id)
	if errors.Is(err, store.ErrProjectNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return p, true
}

// handleProjects lists the catalog with a preview, file counts and ready models per project.
func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	if s.projects == nil {
		writeJSON(w, http.StatusOK, []ProjectSummary{})
		return
	}
	list, err := s.store.ListProjects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	files, err := s.store.ProjectFiles(r.Context(), 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byProject := map[int64][]store.ProjectFile{}
	for _, f := range files {
		byProject[f.ProjectID] = append(byProject[f.ProjectID], f)
	}
	out := make([]ProjectSummary, 0, len(list))
	for _, p := range list {
		sum := ProjectSummary{Project: p, Counts: map[string]int{}, Models: []string{}}
		sum.Cover = projects.CoverOf(p, byProject[p.ID], "")
		seen := map[string]bool{}
		variants := map[string]bool{}
		for _, f := range byProject[p.ID] {
			sum.Counts[f.Kind]++
			if v := projects.VariantOf(f.Path); v != "" && !variants[v] {
				variants[v] = true
				sum.Variants++
			}
			if projects.Printable(f) {
				if m := projects.PrinterModel(f); m != "" && !seen[strings.ToLower(m)] {
					seen[strings.ToLower(m)] = true
					sum.Models = append(sum.Models, m)
				}
			}
		}
		if s.intake != nil {
			sum.DeleteAt = s.intake.DeleteAt(r.Context(), p)
		}
		out = append(out, sum)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProjectTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.store.ProjectTags(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if s.projects == nil {
		writeError(w, http.StatusNotFound, "projects are not available")
		return
	}
	var in projects.Input
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	p, err := s.projects.Create(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

// ProjectDetail is one project with its files and the printers it may go to.
type ProjectDetail struct {
	Project *store.Project    `json:"project"`
	Dir     string            `json:"dir"`
	Files   []projects.File   `json:"files"`
	Targets []projects.Target `json:"targets"`
	// Variants of the product with their plates per printer model.
	Variants []projects.Variant `json:"variants"`
	// DeleteAt is when the farm deletes a one-off product by itself; left out
	// for others and while a task of it is open.
	DeleteAt time.Time `json:"delete_at,omitzero"`
}

// handleProject reads the project folder again (files added by hand are picked
// up) and returns the project with its files and target printers.
func (s *Server) handleProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	s.writeProjectDetail(w, r, p)
}

func (s *Server) writeProjectDetail(w http.ResponseWriter, r *http.Request, p *store.Project) {
	files, err := s.projects.Sync(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	targets, err := s.projects.Targets(r.Context(), p, files)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	d := ProjectDetail{Project: p, Dir: s.projects.Dir(p), Files: files, Targets: targets,
		Variants: s.projects.Variants(p, files)}
	if s.intake != nil {
		d.DeleteAt = s.intake.DeleteAt(r.Context(), *p)
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var in projects.Input
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	p, err := s.projects.Update(r.Context(), p.ID, in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeProjectDetail(w, r, p)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	if err := s.projects.Delete(r.Context(), p.ID, store.DeletedByHand); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.log.Info("project deleted", "project", p.Code, "name", p.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// UploadResult is the outcome for one uploaded file.
type UploadResult struct {
	Name   string         `json:"name"`
	File   *projects.File `json:"file,omitempty"`
	Error  string         `json:"error,omitempty"`
	Exists bool           `json:"exists,omitempty"` // not saved: the name is taken (send again with ?replace=1)
}

// handleUploadProjectFiles stores the files of a multipart upload (field "files")
// in the project, each in the sub-folder of its kind. ?replace=1 overwrites.
func (s *Server) handleUploadProjectFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	replace := r.URL.Query().Get("replace") != ""
	variant := r.URL.Query().Get("variant")
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "need a multipart upload")
		return
	}
	results := []UploadResult{}
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		if part.FileName() == "" {
			part.Close()
			continue
		}
		res := UploadResult{Name: part.FileName()}
		f, err := s.projects.UploadTo(r.Context(), p, variant, part.FileName(), part, replace)
		switch {
		case errors.Is(err, projects.ErrExists):
			res.Exists = true
			res.Error = err.Error()
		case err != nil:
			res.Error = err.Error()
		default:
			res.File = &f
		}
		part.Close()
		results = append(results, res)
	}
	saved := 0
	for _, res := range results {
		if res.File != nil {
			saved++
		}
	}
	s.log.Info("project files uploaded", "project", p.Code, "saved", saved, "of", len(results))
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) projectFile(w http.ResponseWriter, r *http.Request) (*store.Project, int64, bool) {
	p, ok := s.project(w, r)
	if !ok {
		return nil, 0, false
	}
	fid, err := strconv.ParseInt(r.PathValue("fid"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "file not found")
		return nil, 0, false
	}
	return p, fid, true
}

// handleProjectFile serves a project file (?download=1 to save it).
func (s *Server) handleProjectFile(w http.ResponseWriter, r *http.Request) {
	p, fid, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	_, full, err := s.projects.FilePath(r.Context(), p, fid)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	disp := "inline"
	if r.URL.Query().Get("download") != "" {
		disp = "attachment"
	}
	name := filepath.Base(full)
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q; filename*=UTF-8''%s", disp,
		asciiName(name), pathEscape(name)))
	http.ServeFile(w, r, full)
}

func (s *Server) handleProjectThumb(w http.ResponseWriter, r *http.Request) {
	p, fid, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	var tp string
	var err error
	switch r.URL.Query().Get("size") {
	case "s":
		tp, err = s.projects.PreviewPath(r.Context(), p, fid, projects.PreviewSmall)
	case "m":
		tp, err = s.projects.PreviewPath(r.Context(), p, fid, projects.PreviewMedium)
	default:
		tp, err = s.projects.ThumbPath(r.Context(), p, fid)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// The UI adds the file's change time to the address, so a versioned
	// picture never changes: the browser keeps it.
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=60")
	}
	http.ServeFile(w, r, tp)
}

func (s *Server) handleDeleteProjectFile(w http.ResponseWriter, r *http.Request) {
	p, fid, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	switch err := s.projects.DeleteFile(r.Context(), p, fid); {
	case errors.Is(err, projects.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleOpenProject opens the project folder, or one file with its program
// ({"file_id": n}), on the server computer: the slicer for a 3MF.
func (s *Server) handleOpenProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.project(w, r)
	if !ok {
		return
	}
	var req struct {
		FileID int64 `json:"file_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	target := s.projects.Dir(p)
	if req.FileID > 0 {
		_, full, err := s.projects.FilePath(r.Context(), p, req.FileID)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		// Only model and slicer files: an uploaded program must never be started.
		if !openableExt[strings.ToLower(filepath.Ext(full))] {
			writeError(w, http.StatusBadRequest, "only 3MF and model files can be opened")
			return
		}
		target = full
	}
	if err := openOnServer(target); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// openableExt are the files that may be opened with their program on the server.
var openableExt = map[string]bool{".3mf": true, ".stl": true, ".step": true, ".stp": true, ".obj": true, ".amf": true}

// openOnServer opens a folder or a file with its default program on this computer.
func openOnServer(target string) error {
	if _, err := os.Stat(target); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func asciiName(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, s)
}

func pathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// handleFixProject repairs a slicer project ({"fixes": ["tower", "mesh",
// "wall_angle"]}, none = all offered) in the background; the state is in the
// file's slice (fixing, fix_error).
func (s *Server) handleFixProject(w http.ResponseWriter, r *http.Request) {
	p, fid, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	var req struct {
		Fixes []string `json:"fixes"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	switch err := s.projects.FixProject(r.Context(), p, fid, req.Fixes); {
	case errors.Is(err, projects.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// handleReslice slices a slicer project again.
func (s *Server) handleReslice(w http.ResponseWriter, r *http.Request) {
	p, fid, ok := s.projectFile(w, r)
	if !ok {
		return
	}
	if err := s.projects.Reslice(r.Context(), p, fid); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
