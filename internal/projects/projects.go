// Package projects keeps the catalog of print projects. Each project is a
// folder in <data>/projects named <name>_P0012 with sub-folders by file kind:
//
//	source/   models (STL, STEP, OBJ, ...)
//	slicer/   slicer projects (3MF with settings); sub-folders are variants
//	photos/   pictures
//	other/    anything else
//	project.json  a copy of the catalog data, readable without the server
//	.farm/        previews and slicing made by the server
//
// Print files (G-code) are not kept: they are sliced from the slicer project
// when a print is sent (see autoslice.go). A print/ folder of older projects
// and G-code put into the folder by hand are ignored.
//
// The folder is the source of truth for files: files put there by hand (or
// saved straight from a slicer) are picked up when the project is opened.
package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Sub-folder for each kind of file.
var kindDir = map[string]string{
	FileModel:  "source",
	FileSlicer: "slicer",
	FilePrint:  "print",
	FileImage:  "photos",
	FileOther:  "other",
}

const (
	farmDir     = ".farm"
	projectJSON = "project.json"
)

// Errors returned to the web UI.
var (
	ErrExists = errors.New("a file with this name is already in the project")
	// ErrPrintFile refuses G-code: the farm slices the slicer project (3MF) when it prints.
	ErrPrintFile = errors.New("print files (G-code) are not kept: add the slicer project (3MF), the farm slices it when it prints")
	ErrBadName   = errors.New("bad file name")
	ErrNotFound  = errors.New("file not found")
)

// Manager runs the catalog.
type Manager struct {
	log    *slog.Logger
	root   string // <data>/projects
	store  *store.Store
	groups groups.Source

	mu sync.Mutex // one change at a time keeps folders and records in step

	previewMu sync.Mutex // small copies of pictures are made one at a time

	slicing *slicing     // automatic slicing, nil when off
	presets PresetSource // slicer presets for switching projects to other printers, nil = none
	// amsNozzles gives the printer extruders with an AMS on the printers of a model (nil = unknown).
	amsNozzles func(model string) []int
	// filamentIDs: printer filament id -> system filament preset name
	// (presets.FilamentIDs), nil = unknown.
	filamentIDs map[string]string
}

// New creates the manager for the projects folder root.
func New(log *slog.Logger, root string, st *store.Store, gs groups.Source) *Manager {
	return &Manager{log: log, root: root, store: st, groups: gs}
}

// Root is the folder that holds all project folders.
func (m *Manager) Root() string { return m.root }

// Dir is the folder of one project.
func (m *Manager) Dir(p *store.Project) string { return filepath.Join(m.root, p.Folder) }

// FolderName is the folder name of a project: an ASCII slug of the name and the code.
func FolderName(name string, id int64) string {
	s := Slug(name)
	if s == "" {
		s = "project"
	}
	return s + "_" + store.ProjectCode(id)
}

// Input is what the user sets on a project.
type Input struct {
	Name     *string   `json:"name"`
	Kind     *string   `json:"kind"`
	Category *int64    `json:"category_id"`
	Archived *bool     `json:"archived"`
	Notes    *string   `json:"notes"`
	Tags     *[]string `json:"tags"`
	Allow    *[]string `json:"allow"`
	Deny     *[]string `json:"deny"`
	// CoverPath is the project's picture: a file of the project with a
	// preview, "" = picked automatically.
	CoverPath *string `json:"cover_path"`
	// OrderRef is the shop's order number of a one-off order, "" = none.
	OrderRef *string `json:"order_ref"`
}

// NormalizeOrderRef tidies a shop order number: spaces trimmed and folded.
func NormalizeOrderRef(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (in Input) apply(p *store.Project) error {
	if in.Name != nil {
		p.Name = strings.Join(strings.Fields(*in.Name), " ")
	}
	if p.Name == "" || len(p.Name) > 120 {
		return errors.New("the project needs a name (up to 120 characters)")
	}
	if in.Kind != nil {
		p.Kind = *in.Kind
	}
	if p.Kind == "" {
		p.Kind = store.ProjectPermanent
	}
	if p.Kind != store.ProjectPermanent && p.Kind != store.ProjectOneOff {
		return fmt.Errorf("unknown kind %q", p.Kind)
	}
	if in.Category != nil {
		p.CategoryID = *in.Category
	}
	if in.Archived != nil {
		p.Archived = *in.Archived
	}
	if in.Notes != nil {
		if len(*in.Notes) > 20000 {
			return errors.New("notes too long")
		}
		p.Notes = *in.Notes
	}
	if in.Tags != nil {
		p.Tags = *in.Tags
	}
	if in.Allow != nil {
		p.Allow = *in.Allow
	}
	if in.Deny != nil {
		p.Deny = *in.Deny
	}
	if in.OrderRef != nil {
		p.OrderRef = NormalizeOrderRef(*in.OrderRef)
		if len(p.OrderRef) > 60 {
			return errors.New("the order number is too long (up to 60 characters)")
		}
	}
	return nil
}

// Create makes a new project and its folder. By default it may be printed on all printers.
func (m *Manager) Create(ctx context.Context, in Input) (*store.Project, error) {
	p := &store.Project{Allow: []string{groups.AllID}, Deny: []string{}}
	if err := in.apply(p); err != nil {
		return nil, err
	}
	if err := m.checkCategory(ctx, p); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.CreateProject(ctx, p, func(id int64) string { return FolderName(p.Name, id) }); err != nil {
		return nil, err
	}
	dir := m.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = m.store.DropNewProject(ctx, p.ID)
		return nil, err
	}
	for _, d := range []string{"source", "slicer", "print"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	m.writeJSON(p)
	return p, nil
}

// Update changes a project; a new name renames its folder.
func (m *Manager) Update(ctx context.Context, id int64, in Input) (*store.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.store.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := in.apply(p); err != nil {
		return nil, err
	}
	if err := m.checkCategory(ctx, p); err != nil {
		return nil, err
	}
	if in.CoverPath != nil {
		if err := m.checkCover(ctx, p, *in.CoverPath); err != nil {
			return nil, err
		}
		p.CoverPath = *in.CoverPath
	}
	if folder := FolderName(p.Name, p.ID); folder != p.Folder {
		from, to := m.Dir(p), filepath.Join(m.root, folder)
		if err := os.Rename(from, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("cannot rename the folder (is a file of it open?): %w", err)
		}
		p.Folder = folder
	}
	if err := m.store.UpdateProject(ctx, p); err != nil {
		return nil, err
	}
	m.writeJSON(p)
	return p, nil
}

// checkCover accepts "" or a file of the project that has a picture.
func (m *Manager) checkCover(ctx context.Context, p *store.Project, rel string) error {
	if rel == "" {
		return nil
	}
	files, err := m.store.ProjectFiles(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Path == rel && HasPicture(f) {
			return nil
		}
	}
	return errors.New("the picture must be a photo or a slicer project of this product")
}

func (m *Manager) checkCategory(ctx context.Context, p *store.Project) error {
	ok, err := m.store.CategoryExists(ctx, p.CategoryID)
	if err != nil {
		return err
	}
	if !ok {
		return store.ErrCategoryNotFound
	}
	return nil
}

// Delete removes a project with its folder and all files in it, and its queue
// tasks. how is store.DeletedByHand or store.DeletedOneOff; a project that was
// printed leaves a record of it (its print jobs are kept).
func (m *Manager) Delete(ctx context.Context, id int64, how string) error {
	p, err := m.store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	// Background slicing works inside the project folder: stop it first, or it
	// would hold files open or make the folder again when it finishes.
	m.stopSlicing(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	files, _ := m.store.ProjectFiles(ctx, id)
	if p.Folder != "" {
		if err := os.RemoveAll(m.Dir(p)); err != nil {
			return fmt.Errorf("cannot delete the folder (is a file of it open?): %w", err)
		}
	}
	if err := m.store.DeleteProject(ctx, id, how); err != nil {
		return err
	}
	m.forgetFileSlices(files)
	return nil
}

// writeJSON keeps a readable copy of the catalog data in the project folder.
func (m *Manager) writeJSON(p *store.Project) {
	doc := map[string]any{
		"code": p.Code, "name": p.Name, "kind": p.Kind, "category": m.store.CategoryName(context.Background(), p.CategoryID),
		"archived": p.Archived, "tags": p.Tags, "order": p.OrderRef,
		"allow": p.Allow, "deny": p.Deny, "notes": p.Notes, "cover": p.CoverPath, "created_at": p.CreatedAt, "updated_at": p.UpdatedAt,
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(filepath.Join(m.Dir(p), projectJSON), b, 0o644); err != nil {
		m.log.Warn("project.json", "project", p.Code, "err", err)
	}
}

// File is a project file as the UI sees it.
type File struct {
	store.ProjectFile
	Name string `json:"name"`
	// Variant is the product variant the file belongs to ("" = default).
	Variant string `json:"variant"`
	// Estimate is what the slicer says about a slicer project (time, weight,
	// filaments per plate), once it is sliced in the background.
	Estimate *Meta `json:"estimate,omitempty"`
	// Slice is the background slicing state of a slicer project.
	Slice *SliceState `json:"slice,omitempty"`
	// Models is the project switched to the other printer models of the farm.
	Models []ModelSlice `json:"models,omitempty"`
}

// Sync brings the file records of a project in line with its folder: new and
// changed files are read (metadata, preview), vanished ones are forgotten.
func (m *Manager) Sync(ctx context.Context, p *store.Project) ([]File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// The project may have been deleted while the caller held it: reading its
	// folder would make parts of it again.
	if _, err := m.store.GetProject(ctx, p.ID); err != nil {
		return nil, err
	}
	return m.sync(ctx, p)
}

func (m *Manager) sync(ctx context.Context, p *store.Project) ([]File, error) {
	dir := m.Dir(p)
	known, err := m.store.ProjectFiles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	byPath := map[string]store.ProjectFile{}
	for _, f := range known {
		byPath[f.Path] = f
	}
	seen := map[string]bool{}
	changed := false
	out := []File{}
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, full)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == farmDir || rel == "print" || strings.HasPrefix(d.Name(), ".") && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if rel == projectJSON || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "~$") ||
			KindOf(rel) == FilePrint {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		seen[rel] = true
		f, ok := byPath[rel]
		if !ok || f.Size != info.Size() || !f.ModTime.Equal(info.ModTime().UTC()) || staleMeta(f) {
			f = m.index(ctx, p, rel, full, info, f)
			changed = true
		}
		out = append(out, File{ProjectFile: f, Name: path.Base(rel), Variant: VariantOf(rel)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, f := range known {
		if !seen[f.Path] {
			_ = m.store.DeleteProjectFile(ctx, f.ID)
			m.dropThumbs(p, f.ID)
			m.forgetSlice(p, f.ID)
			changed = true
		}
	}
	if changed {
		_ = m.store.TouchProject(ctx, p.ID)
	}
	for i := range out {
		out[i].Slice = m.sliceState(p, out[i].ProjectFile)
		if out[i].Slice != nil && out[i].Slice.State == "done" {
			_, _, out[i].Estimate = m.Estimate(out[i].ProjectFile, "")
		}
		out[i].Models = m.modelSlices(p, out[i].ProjectFile)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// staleMeta tells a slicer project or print file read by an older server.
func staleMeta(f store.ProjectFile) bool {
	if len(f.Meta) == 0 || (f.Kind != FileSlicer && f.Kind != FilePrint) {
		return false
	}
	var v struct {
		V int `json:"v"`
	}
	_ = json.Unmarshal(f.Meta, &v)
	return v.V < MetaVersion
}

// index reads one file and stores its record and preview.
func (m *Manager) index(ctx context.Context, p *store.Project, rel, full string, info fs.FileInfo, f store.ProjectFile) store.ProjectFile {
	f.ProjectID, f.Path, f.Size, f.ModTime = p.ID, rel, info.Size(), info.ModTime().UTC()
	f.Kind = KindOf(rel)
	f.Meta = nil
	var thumb []byte
	if f.Kind == FileSlicer || f.Kind == FilePrint {
		meta, png := Read(full)
		switch {
		case f.Kind == FileSlicer && meta.Sliced:
			f.Kind = FileOther // a sliced plate exported as .3mf: not used, the farm slices itself
		case f.Kind == FileSlicer && meta.IsGeometryOnly() && meta.Error == "":
			f.Kind = FileModel // a 3MF from a CAD program
		}
		if b, err := json.Marshal(meta); err == nil {
			f.Meta = b
		}
		thumb = png
	}
	f.Thumb = len(thumb) > 0
	if err := m.store.SaveProjectFile(ctx, &f); err != nil {
		m.log.Error("project file record", "project", p.Code, "file", rel, "err", err)
		return f
	}
	if f.Thumb {
		tp := m.thumbPath(p, f.ID)
		_ = os.MkdirAll(filepath.Dir(tp), 0o755)
		if err := os.WriteFile(tp, thumb, 0o644); err != nil {
			m.log.Warn("project preview", "file", rel, "err", err)
		}
	} else {
		m.dropThumbs(p, f.ID)
	}
	return f
}

func (m *Manager) thumbPath(p *store.Project, fileID int64) string {
	return filepath.Join(m.Dir(p), farmDir, "thumbs", fmt.Sprintf("%d.png", fileID))
}

// CleanName makes an uploaded file name safe for the disk: no folders, no
// characters Windows forbids.
func CleanName(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") || name == projectJSON || len(name) > 200 {
		return "", ErrBadName
	}
	return name, nil
}

// Upload saves a file into the project, into the sub-folder of its kind.
// An existing file of the same name is replaced only when replace is set.
func (m *Manager) Upload(ctx context.Context, p *store.Project, name string, r io.Reader, replace bool) (File, error) {
	return m.UploadTo(ctx, p, "", name, r, replace)
}

// UploadTo is Upload into a variant: slicer projects and photos go to its
// folder, other files to the shared ones.
func (m *Manager) UploadTo(ctx context.Context, p *store.Project, variant, name string, r io.Reader, replace bool) (File, error) {
	variant, name, tmp, err := m.receive(p, variant, name, r)
	if err != nil {
		return File{}, err
	}
	defer os.Remove(tmp)

	// The kind decides the folder; a .3mf is looked into first.
	kind := KindOf(name)
	if kind == FilePrint {
		return File{}, ErrPrintFile
	}
	if kind == FileSlicer {
		meta, _ := ReadAs(tmp, name)
		if meta.Sliced {
			return File{}, ErrPrintFile
		} else if meta.IsGeometryOnly() && meta.Error == "" {
			kind = FileModel
		}
	}
	rel := variantPath(kind, variant, name)
	if kind != FileSlicer {
		return m.place(ctx, p, tmp, rel, replace)
	}
	// A variant has one slicer project, printed on every printer model (the
	// farm switches it to the others): a new one replaces it.
	known, err := m.store.ProjectFiles(ctx, p.ID)
	if err != nil {
		return File{}, err
	}
	var others []store.ProjectFile
	for _, f := range known {
		if f.Kind == FileSlicer && VariantOf(f.Path) == variant && f.Path != rel {
			others = append(others, f)
		}
	}
	if len(others) > 0 && !replace {
		return File{}, fmt.Errorf("%w: the variant already has the slicer project %s (one per variant: the farm switches it to the other printers)",
			ErrExists, path.Base(others[0].Path))
	}
	same := slices.ContainsFunc(known, func(f store.ProjectFile) bool { return f.Path == rel })
	f, err := m.place(ctx, p, tmp, rel, replace)
	if err != nil {
		return f, err
	}
	if same {
		if err := m.store.SetFileReplaced(ctx, f.ID, time.Now()); err != nil {
			m.log.Warn("replaced project not recorded", "project", p.Code, "file", rel, "err", err)
		}
	}
	for _, o := range others {
		if err := m.DeleteFile(ctx, p, o.ID); err != nil {
			m.log.Warn("old slicer project not deleted", "project", p.Code, "file", o.Path, "err", err)
		}
	}
	return f, nil
}

// SaveVariantFile stores a file of any kind right in a variant's folder
// (slicer/<variant>/, slicer/ for the main variant), replacing a file of the
// same name: what a sending program keeps with a variant (its parameters,
// a rendered preview).
func (m *Manager) SaveVariantFile(ctx context.Context, p *store.Project, variant, name string, r io.Reader) (File, error) {
	variant, name, tmp, err := m.receive(p, variant, name, r)
	if err != nil {
		return File{}, err
	}
	defer os.Remove(tmp)
	if KindOf(name) == FilePrint {
		return File{}, ErrPrintFile
	}
	dir := kindDir[FileSlicer]
	if variant != "" {
		dir = path.Join(dir, variant)
	}
	return m.place(ctx, p, tmp, dir+"/"+name, true)
}

// receive checks the names and copies the upload into a temporary file of the
// project (removed by the caller).
func (m *Manager) receive(p *store.Project, variant, name string, r io.Reader) (string, string, string, error) {
	if variant != "" {
		v, err := VariantName(variant)
		if err != nil {
			return "", "", "", err
		}
		variant = v
	}
	name, err := CleanName(name)
	if err != nil {
		return "", "", "", err
	}
	tmpDir := filepath.Join(m.Dir(p), farmDir, "upload")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return "", "", "", err
	}
	tmp, err := os.CreateTemp(tmpDir, "up-*")
	if err != nil {
		return "", "", "", err
	}
	_, err = io.Copy(tmp, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", "", "", err
	}
	return variant, name, tmp.Name(), nil
}

// place moves a received file to rel inside the project and records it.
func (m *Manager) place(ctx context.Context, p *store.Project, tmp, rel string, replace bool) (File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := filepath.Join(m.Dir(p), filepath.FromSlash(rel))
	if _, err := os.Stat(target); err == nil && !replace {
		return File{}, ErrExists
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return File{}, err
	}
	_ = os.Remove(target)
	if err := os.Rename(tmp, target); err != nil {
		return File{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return File{}, err
	}
	known, _ := m.store.ProjectFiles(ctx, p.ID)
	var prev store.ProjectFile
	for _, f := range known {
		if f.Path == rel {
			prev = f
		}
	}
	f := m.index(ctx, p, rel, target, info, prev)
	_ = m.store.TouchProject(ctx, p.ID)
	return File{ProjectFile: f, Name: path.Base(rel), Variant: VariantOf(rel)}, nil
}

// FilePath returns the full path of a project file by its record id.
func (m *Manager) FilePath(ctx context.Context, p *store.Project, fileID int64) (store.ProjectFile, string, error) {
	files, err := m.store.ProjectFiles(ctx, p.ID)
	if err != nil {
		return store.ProjectFile{}, "", err
	}
	for _, f := range files {
		if f.ID == fileID {
			return f, filepath.Join(m.Dir(p), filepath.FromSlash(f.Path)), nil
		}
	}
	return store.ProjectFile{}, "", ErrNotFound
}

// ThumbPath returns the preview of a file, or the file itself for pictures.
func (m *Manager) ThumbPath(ctx context.Context, p *store.Project, fileID int64) (string, error) {
	f, full, err := m.FilePath(ctx, p, fileID)
	if err != nil {
		return "", err
	}
	if f.Thumb {
		return m.thumbPath(p, f.ID), nil
	}
	if f.Kind == FileImage {
		return full, nil
	}
	return "", ErrNotFound
}

// DeleteFile removes one file from the project folder.
func (m *Manager) DeleteFile(ctx context.Context, p *store.Project, fileID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, full, err := m.FilePath(ctx, p, fileID)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot delete the file (is it open?): %w", err)
	}
	m.dropThumbs(p, fileID)
	m.forgetSlice(p, fileID)
	if err := m.store.DeleteProjectFile(ctx, fileID); err != nil {
		return err
	}
	return m.store.TouchProject(ctx, p.ID)
}

// SyncAll re-reads every project folder (at start, to pick up changes made
// while the server was off).
func (m *Manager) SyncAll(ctx context.Context) {
	list, err := m.store.ListProjects(ctx)
	if err != nil {
		m.log.Error("projects sync", "err", err)
		return
	}
	start := time.Now()
	for i := range list {
		if ctx.Err() != nil {
			return
		}
		if _, err := m.Sync(ctx, &list[i]); err != nil {
			m.log.Warn("project sync", "project", list[i].Code, "err", err)
		}
	}
	if len(list) > 0 {
		m.log.Info("projects synced", "projects", len(list), "took", time.Since(start).Round(time.Millisecond))
	}
}

// Target is a printer a project may be printed on.
type Target struct {
	PrinterID string  `json:"printer_id"`
	Model     string  `json:"model"`
	Ready     bool    `json:"ready"` // a print file for its model is in the project
	FileIDs   []int64 `json:"file_ids,omitempty"`
}

// Targets lists the printers a project may be printed on, and whether a
// slicer project for each printer's model is there (its own, or one switched to it).
func (m *Manager) Targets(ctx context.Context, p *store.Project, files []File) ([]Target, error) {
	all, err := m.groups.List(ctx)
	if err != nil {
		return nil, err
	}
	statuses := map[string]printer.Status{}
	for _, s := range m.groups.Printers() {
		statuses[s.ID] = s
	}
	out := []Target{}
	for _, id := range groups.Resolve(all, p.Allow, p.Deny) {
		t := Target{PrinterID: id, Model: groups.ModelOf(statuses[id])}
		for _, f := range files {
			if !Printable(f.ProjectFile) {
				continue
			}
			ok := SameModel(PrinterModel(f.ProjectFile), t.Model) &&
				(f.Slice == nil || f.Slice.State != "cannot")
			for _, ms := range f.Models {
				if SameModel(ms.Model, t.Model) && ms.Slice != nil && ms.Slice.State != "cannot" {
					ok = true
				}
			}
			if ok {
				t.Ready = true
				t.FileIDs = append(t.FileIDs, f.ID)
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// PrinterModel is the printer model a file was made for ("" when unknown).
func PrinterModel(f store.ProjectFile) string {
	if len(f.Meta) == 0 {
		return ""
	}
	var m struct {
		PrinterModel string `json:"printer_model"`
	}
	_ = json.Unmarshal(f.Meta, &m)
	return m.PrinterModel
}

// SameModel compares printer model names loosely: "Bambu Lab H2D" and
// "H2D", "Creality K2 Plus" and "K2 Plus" match.
func SameModel(a, b string) bool {
	na, nb := squash(a), squash(b)
	if na == "" || nb == "" {
		return false
	}
	return na == nb || strings.HasSuffix(na, nb) || strings.HasSuffix(nb, na)
}

func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ModelFromName finds a farm printer model named in a file name: "cat_h2s.gcode.3mf"
// gives "Bambu Lab H2S". The longest matching model code wins ("h2d" over "h2").
func ModelFromName(name string, models []string) string {
	n := squash(name)
	best, bestLen := "", 0
	for _, m := range models {
		code := modelCode(m)
		if len(code) >= 2 && strings.Contains(n, code) && len(code) > bestLen {
			best, bestLen = m, len(code)
		}
	}
	return best
}

// modelCode is the short code of a model: "Bambu Lab H2S" -> "h2s", "Creality K2 Plus" -> "k2plus".
func modelCode(model string) string {
	m := strings.ToLower(model)
	for _, brand := range []string{"bambu lab", "bambulab", "creality", "prusa", "anycubic", "elegoo", "sovol", "qidi"} {
		m = strings.TrimPrefix(strings.TrimSpace(m), brand)
	}
	return squash(m)
}
