// Package intake receives print projects from other programs (a model
// generator, a design tool): one call puts slicer projects (3MF) into the
// catalog - finding or creating the category, the product and the variant -
// and may add a print task to the queue. Printing itself is still started by
// a person from the queue.
//
// The rules a sender relies on are documented for it in pack/ (a skill for an
// AI assistant plus a Python client); keep them in step with this file.
package intake

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/queue"
	"github.com/kuzubov/farmchestra/internal/store"
)

// APIVersion changes when a sender would have to change.
// 2: one slicer project per variant, switched by the farm to the other
// printer models; lock_model; printers in the answer.
const APIVersion = 2

// Error codes a sender can act on (Error.Code).
const (
	CodeBadRequest = "bad_request" // the meta is wrong: fix the request
	CodeBadFile    = "bad_file"    // a file cannot be used: fix the file
	CodeExists     = "exists"      // the variant has a slicer project already: ask, then send with replace
	CodeQueue      = "queue"       // saved, but the task could not be added
)

// Error is a refusal with a code for the sender.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"error"`
	// Existing lists the files already there (code exists).
	Existing []Existing `json:"existing,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// UnmarshalJSON reads replace as a bool or as a product code. Unknown
// fields are refused, so typos are caught.
func (m *Meta) UnmarshalJSON(b []byte) error {
	type plain Meta
	var v struct {
		plain
		Replace json.RawMessage `json:"replace"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*m = Meta(v.plain)
	m.Replace, m.ReplaceCode = false, ""
	raw := strings.TrimSpace(string(v.Replace))
	if raw == "" || raw == "null" {
		return nil
	}
	if err := json.Unmarshal(v.Replace, &m.Replace); err == nil {
		return nil
	}
	var code string
	if err := json.Unmarshal(v.Replace, &code); err != nil {
		return errors.New(`replace must be true, false or a product code like "P0153"`)
	}
	if code = strings.ToUpper(strings.TrimSpace(code)); code != "" {
		m.Replace, m.ReplaceCode = true, code
	}
	return nil
}

func fail(code, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// Existing is a slicer project already in the variant (with its printer model).
type Existing struct {
	Model string `json:"model"`
	File  string `json:"file"`
}

// Meta is what the sender says about the files.
type Meta struct {
	Source   string `json:"source"`   // the sending program, e.g. "shop_generators"
	Category string `json:"category"` // display name; created when missing
	Product  string `json:"product"`  // matched by name (case, spaces, "_" and "-" ignored)
	Variant  string `json:"variant"`  // "" = the main variant
	OneOff   bool   `json:"one_off"`  // a single order: hidden from the catalog, deleted after printing
	// Parent is the catalog product a one-off order is made for (matched like
	// product, in the category sent); "" = the product of the same name. The
	// product's page sums up the orders made for it.
	Parent string `json:"parent"`
	// Order is the shop's order number of a one-off order: a send with the
	// number of an order the farm has goes to that order; without a number
	// every one-off send is a new order, whatever its name.
	Order string `json:"order"`
	// Replace puts the new slicer project in place of the variant's project.
	// In JSON it is true/false or a product code ("P0153"): the code names
	// the very product (or one-off order) to change, ReplaceCode.
	Replace     bool   `json:"replace"`
	ReplaceCode string `json:"-"`
	// LockModel: print the variant only on the printer model of its project,
	// never switched to another one; nil keeps the variant's setting.
	LockModel *bool    `json:"lock_model"`
	Notes     string   `json:"notes"` // product notes, used when the product is created
	Tags      []string `json:"tags"`  // added to the product
	// Params are the settings the variant was made with, kept as ParamsFile.
	Params json.RawMessage `json:"params"`
	// Queue adds a print task for the variant when set.
	Queue *QueueRequest `json:"queue"`
}

// QueueRequest is the task to add.
type QueueRequest struct {
	Sets   int    `json:"sets"`   // how many times every plate is printed, default 1
	Colors string `json:"colors"` // "file" (colours of the 3MF, default) or "manual"
	Name   string `json:"name"`
	Notes  string `json:"notes"`
	// Night: the queue proposes the long plates in the farm's night window.
	Night bool `json:"night"`
}

// Upload is a received file, stored in a temporary file by the caller.
type Upload struct {
	Name string
	Path string
}

// Result tells the sender what happened.
type Result struct {
	Project  ProjectRef `json:"project"`
	Category *NamedRef  `json:"category"`
	Variant  VariantRef `json:"variant"`
	Files    []FileRef  `json:"files"`
	// Printers tells, for every printer model of the farm, whether the
	// variant can be printed on it.
	Printers []PrinterRef `json:"printers"`
	Task     *TaskRef     `json:"task"`
	Warnings []string     `json:"warnings"`
}

// PrinterRef is one printer model of the farm and the variant.
type PrinterRef struct {
	Model string `json:"model"`
	// How: "own" (the project is made for it), "switched" (the farm switches
	// the project to it) or "no" (Problem and Text tell why).
	How     string `json:"how"`
	Problem string `json:"problem,omitempty"` // does_not_fit, no_presets, no_process, no_filament, nozzles, locked
	Text    string `json:"text,omitempty"`
	// Process is the process preset used when switched; ProcessFrom the
	// project's own when the printer has no preset of that name.
	Process     string `json:"process,omitempty"`
	ProcessFrom string `json:"process_from,omitempty"`
}

// ProjectRef names the product.
type ProjectRef struct {
	ID      int64  `json:"id"`
	Code    string `json:"code"`
	Name    string `json:"name"`
	OneOff  bool   `json:"one_off"`
	Order   string `json:"order,omitempty"` // the shop's order number of a one-off order
	Created bool   `json:"created"`
	// Parent is the catalog product a one-off order is linked to.
	Parent *ParentRef `json:"parent,omitempty"`
	URL    string     `json:"url"` // path in the farm UI
}

// NamedRef names a category.
type NamedRef struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Created bool   `json:"created"`
}

// ParentRef names the catalog product of a one-off order.
type ParentRef struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// VariantRef names the variant.
type VariantRef struct {
	Name      string `json:"name"`
	Created   bool   `json:"created"`
	LockModel bool   `json:"lock_model"`
}

// FileRef is one stored slicer project.
type FileRef struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Model    string `json:"model"`
	Plates   int    `json:"plates"`
	Replaced bool   `json:"replaced"`
	// TowerIssues: plates whose wipe tower stands on or too close to the
	// parts; the farm's slicer refuses such a file. Each says how to fix it
	// (fix_x/fix_y, or disable). Also in warnings.
	TowerIssues []projects.TowerIssue `json:"tower_issues,omitempty"`
}

// TaskRef is the added queue task.
type TaskRef struct {
	ID   int64  `json:"id"`
	Sets int    `json:"sets"`
	URL  string `json:"url"`
}

// Service receives projects; one at a time.
type Service struct {
	log      *slog.Logger
	store    *store.Store
	projects *projects.Manager
	queue    *queue.Queue

	mu sync.Mutex
}

// New creates the service.
func New(log *slog.Logger, st *store.Store, pm *projects.Manager, q *queue.Queue) *Service {
	return &Service{log: log, store: st, projects: pm, queue: q}
}

// checked is a 3MF that passed the checks.
type checked struct {
	Upload
	model  string
	plates int
	tower  []projects.TowerIssue
}

// Receive stores the slicer projects of a sender and adds the task. Every
// file is checked before anything is created, so a refused request changes
// nothing.
func (s *Service) Receive(ctx context.Context, m Meta, files []Upload, preview *Upload) (*Result, error) {
	m.Category = strings.Join(strings.Fields(m.Category), " ")
	m.Product = strings.Join(strings.Fields(m.Product), " ")
	m.Variant = strings.TrimSpace(m.Variant)
	m.Order = projects.NormalizeOrderRef(m.Order)
	m.ReplaceCode = strings.ToUpper(strings.TrimSpace(m.ReplaceCode))
	if m.ReplaceCode != "" {
		m.Replace = true
	}
	if len(m.Order) > 60 {
		return nil, fail(CodeBadRequest, "order must be up to 60 characters")
	}
	if m.Order != "" && !m.OneOff {
		return nil, fail(CodeBadRequest, "order is for one-off orders only: send it with one_off")
	}
	if m.Product == "" {
		return nil, fail(CodeBadRequest, "product is required")
	}
	if len(files) == 0 {
		return nil, fail(CodeBadRequest, "no slicer project (3MF) sent")
	}
	if len(files) > 1 {
		return nil, fail(CodeBadRequest, "%d slicer projects sent: send ONE per variant, made for any farm printer - the farm switches it to the other printer models",
			len(files))
	}
	if m.Variant != "" {
		v, err := projects.VariantName(m.Variant)
		if err != nil {
			return nil, fail(CodeBadRequest, "bad variant name %q", m.Variant)
		}
		m.Variant = v
	}
	if len(m.Params) > 0 && !json.Valid(m.Params) {
		return nil, fail(CodeBadRequest, "params must be JSON")
	}
	if m.Queue != nil {
		if m.Queue.Sets == 0 {
			m.Queue.Sets = 1
		}
		if m.Queue.Sets < 1 || m.Queue.Sets > 10000 {
			return nil, fail(CodeBadRequest, "queue.sets must be 1 to 10000")
		}
		if c := m.Queue.Colors; c != "" && c != store.ColorsFile && c != store.ColorsManual && c != store.ColorsSame && c != store.ColorsOne {
			return nil, fail(CodeBadRequest, "queue.colors must be %q, %q, %q or %q", store.ColorsFile, store.ColorsManual, store.ColorsSame, store.ColorsOne)
		}
	}
	if preview != nil && projects.KindOf(preview.Name) != projects.FileImage {
		return nil, fail(CodeBadFile, "%s: the preview must be a picture (PNG, JPEG)", preview.Name)
	}

	c, err := check(files[0])
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	res := &Result{Files: []FileRef{}, Warnings: []string{}}

	kind := store.ProjectPermanent
	if m.OneOff {
		kind = store.ProjectOneOff
	}
	var p *store.Project
	var err2 error
	switch {
	case m.ReplaceCode != "":
		// The sender names the very product or order to change.
		p, err2 = s.byCode(ctx, m.ReplaceCode, kind)
	case m.OneOff && m.Order != "":
		p, err2 = s.findOrder(ctx, m.Order)
	case m.OneOff:
		// Without an order number every one-off send is a new order: customs
		// often share a name, and one never takes another's place.
		if m.Replace {
			res.Warnings = append(res.Warnings, `replace ignored: a one-off send without order or a product code in replace is always a new order`)
			m.Replace = false
		}
	default:
		p, err2 = s.findProject(ctx, m.Product, kind, m.Category)
	}
	if err2 != nil {
		return nil, err2
	}

	// A variant has one slicer project: one already there is replaced only
	// when the sender says so (asked before anything is created).
	var existing []projects.File
	if p != nil {
		all, err := s.projects.Sync(ctx, p)
		if err != nil {
			return nil, err
		}
		for _, f := range all {
			if f.Kind == projects.FileSlicer && f.Variant == m.Variant {
				existing = append(existing, f)
			}
		}
		if len(existing) > 0 && !m.Replace {
			e := fail(CodeExists, "%s %s / %s already has a slicer project (%s): send again with replace to put the new one in its place",
				p.Code, p.Name, variantLabel(m.Variant), existing[0].Name)
			for _, f := range existing {
				e.Existing = append(e.Existing, Existing{Model: projects.PrinterModel(f.ProjectFile), File: f.Path})
			}
			return nil, e
		}
	}

	if m.Category != "" && (p == nil || p.CategoryID == 0) {
		cat, created, err := s.category(ctx, m.Category)
		if err != nil {
			return nil, err
		}
		res.Category = &NamedRef{ID: cat.ID, Name: cat.Name, Created: created}
	}
	if p == nil {
		in := projects.Input{Name: &m.Product, Kind: &kind, Notes: &m.Notes, Tags: &m.Tags}
		if m.Order != "" {
			in.OrderRef = &m.Order
		}
		if res.Category != nil {
			in.Category = &res.Category.ID
		}
		if p, err = s.projects.Create(ctx, in); err != nil {
			return nil, fail(CodeBadRequest, "cannot create the product: %v", err)
		}
		res.Project.Created = true
	} else {
		in := projects.Input{}
		if res.Category != nil {
			in.Category = &res.Category.ID
		}
		if len(m.Tags) > 0 {
			tags := append(append([]string{}, p.Tags...), m.Tags...)
			in.Tags = &tags
		}
		if in.Category != nil || in.Tags != nil {
			if p, err = s.projects.Update(ctx, p.ID, in); err != nil {
				return nil, err
			}
		}
		if res.Category == nil && p.CategoryID != 0 {
			res.Category = &NamedRef{ID: p.CategoryID, Name: s.store.CategoryName(ctx, p.CategoryID)}
		}
	}
	res.Project = ProjectRef{ID: p.ID, Code: p.Code, Name: p.Name, OneOff: p.Kind == store.ProjectOneOff, Order: p.OrderRef,
		Created: res.Project.Created, URL: fmt.Sprintf("#/projects/%d", p.ID)}
	if p.Kind == store.ProjectOneOff {
		ref, warn, err := s.linkParent(ctx, p, m)
		if err != nil {
			return nil, err
		}
		res.Project.Parent = ref
		if warn != "" {
			res.Warnings = append(res.Warnings, warn)
		}
	} else if m.Parent != "" {
		res.Warnings = append(res.Warnings, "parent is used for one-off orders only: ignored")
	}

	res.Variant.Name = m.Variant
	if m.Variant != "" {
		if _, err := s.projects.CreateVariant(ctx, p, m.Variant); err == nil {
			res.Variant.Created = true
		} else if !errors.Is(err, projects.ErrVariantExists) {
			return nil, err
		}
	}

	ref := FileRef{Name: c.Name, Model: c.model, Plates: c.plates, TowerIssues: c.tower}
	for _, is := range c.tower {
		res.Warnings = append(res.Warnings, c.Name+": "+is.Text)
	}
	stored, err := s.store3MF(ctx, p, m.Variant, c, m.Replace)
	if err != nil {
		return nil, err
	}
	ref.Name, ref.Path = stored.Name, stored.Path
	// The new project is in (the catalog removed the old ones of the variant).
	ref.Replaced = len(existing) > 0
	res.Files = append(res.Files, ref)
	if m.LockModel != nil {
		if err := s.projects.SetVariantSettings(ctx, p, m.Variant, projects.VariantSettings{LockModel: *m.LockModel}); err != nil {
			res.Warnings = append(res.Warnings, "lock_model not saved: "+err.Error())
		}
	}
	res.Variant.LockModel = s.projects.VariantSettings(p, m.Variant).LockModel
	res.Printers = s.printers(ctx, p, stored.Path)
	for _, pr := range res.Printers {
		if pr.How == "no" && pr.Problem != "locked" {
			res.Warnings = append(res.Warnings, pr.Model+": "+pr.Text)
		}
	}

	if len(m.Params) > 0 {
		doc, _ := json.MarshalIndent(map[string]any{"source": m.Source, "sent_at": time.Now().UTC().Format(time.RFC3339),
			"params": m.Params}, "", "  ")
		if _, err := s.projects.SaveVariantFile(ctx, p, m.Variant, projects.ParamsFile, bytes.NewReader(doc)); err != nil {
			res.Warnings = append(res.Warnings, "parameters not saved: "+err.Error())
		}
	}
	if preview != nil {
		if err := s.savePreview(ctx, p, m.Variant, *preview); err != nil {
			res.Warnings = append(res.Warnings, "preview not saved: "+err.Error())
		}
	}

	if m.Queue != nil {
		t, err := s.queue.Create(ctx, queue.TaskInput{ProjectID: p.ID, Variant: m.Variant, Sets: m.Queue.Sets,
			Colors: m.Queue.Colors, Name: m.Queue.Name, Notes: m.Queue.Notes, Night: &m.Queue.Night})
		if err != nil {
			// The files are stored: the sender reports it, the task can be added in the farm.
			res.Warnings = append(res.Warnings, "the print task was not added: "+err.Error())
		} else {
			res.Task = &TaskRef{ID: t.ID, Sets: t.Sets, URL: "#/queue"}
		}
	}
	s.log.Info("intake", "source", m.Source, "project", p.Code, "name", p.Name, "variant", m.Variant,
		"files", len(res.Files), "created", res.Project.Created, "task", res.Task != nil, "warnings", len(res.Warnings))
	return res, nil
}

// check reads one sent file: a slicer project for a known printer model.
func check(f Upload) (checked, error) {
	if projects.KindOf(f.Name) != projects.FileSlicer {
		if projects.KindOf(f.Name) == projects.FilePrint {
			return checked{}, fail(CodeBadFile, "%s: G-code is not accepted, send the slicer project (3MF): the farm slices it when it prints", f.Name)
		}
		return checked{}, fail(CodeBadFile, "%s: only slicer projects (.3mf) are accepted", f.Name)
	}
	meta, _ := projects.ReadAs(f.Path, f.Name)
	switch {
	case meta.Error != "":
		return checked{}, fail(CodeBadFile, "%s: cannot be read: %s", f.Name, meta.Error)
	case meta.Sliced:
		return checked{}, fail(CodeBadFile, "%s: a sliced plate (G-code inside), send the slicer project instead", f.Name)
	case meta.IsGeometryOnly():
		return checked{}, fail(CodeBadFile, "%s: geometry only, no printer settings: save it as a Bambu Studio / OrcaSlicer project", f.Name)
	case meta.PrinterModel == "":
		return checked{}, fail(CodeBadFile, "%s: the printer model is not set in the project", f.Name)
	}
	return checked{Upload: f, model: meta.PrinterModel, plates: len(projects.PlatesOf(meta)), tower: projects.TowerIssues(meta)}, nil
}

func (s *Service) store3MF(ctx context.Context, p *store.Project, variant string, c checked, replace bool) (projects.File, error) {
	r, err := os.Open(c.Path)
	if err != nil {
		return projects.File{}, err
	}
	defer r.Close()
	f, err := s.projects.UploadTo(ctx, p, variant, c.Name, r, replace)
	if errors.Is(err, projects.ErrExists) {
		return f, &Error{Code: CodeExists, Message: fmt.Sprintf("%s: a file with this name is already in %s: rename it or send with replace",
			c.Name, p.Name)}
	}
	return f, err
}

func (s *Service) savePreview(ctx context.Context, p *store.Project, variant string, u Upload) error {
	r, err := os.Open(u.Path)
	if err != nil {
		return err
	}
	defer r.Close()
	// One preview per variant: the old one (maybe another format) goes.
	files, _ := s.projects.Sync(ctx, p)
	for _, f := range files {
		if f.Variant == variant && projects.IsRender(f.ProjectFile) {
			_ = s.projects.DeleteFile(ctx, p, f.ID)
		}
	}
	_, err = s.projects.SaveVariantFile(ctx, p, variant, projects.RenderName+strings.ToLower(path.Ext(u.Name)), r)
	return err
}

// printers tells for every printer model of the farm whether the variant's
// new project (path) can be printed on it.
func (s *Service) printers(ctx context.Context, p *store.Project, path string) []PrinterRef {
	out := []PrinterRef{}
	files, err := s.projects.Sync(ctx, p)
	if err != nil {
		return out
	}
	for _, f := range files {
		if f.Path != path {
			continue
		}
		own := projects.PrinterModel(f.ProjectFile)
		var meta projects.Meta
		_ = json.Unmarshal(f.Meta, &meta)
		ownFit := projects.OwnFit(meta)
		for _, model := range s.projects.FarmModels() {
			if projects.SameModel(model, own) {
				if ownFit != "" {
					out = append(out, PrinterRef{Model: model, How: "no", Problem: "does_not_fit", Text: ownFit})
				} else {
					out = append(out, PrinterRef{Model: model, How: "own"})
				}
			}
		}
		if len(out) == 0 {
			out = append(out, PrinterRef{Model: own, How: "own", Text: "no printer of this model on the farm"})
		}
		for _, ms := range f.Models {
			pr := PrinterRef{Model: ms.Model, How: "switched"}
			if ms.Slice != nil && ms.Slice.Switch != nil {
				sw := ms.Slice.Switch
				pr.Process, pr.ProcessFrom = sw.Process, sw.ProcessFrom
				if !sw.OK() {
					pr = PrinterRef{Model: ms.Model, How: "no", Problem: sw.Problem, Text: sw.Text}
				}
			}
			out = append(out, pr)
		}
	}
	return out
}

// findProject finds a product by name among products of the same kind. With
// a category the product must be in it (or in none): products of the same name
// in two categories are two products (a cutter and a stamp of one design).
func (s *Service) findProject(ctx context.Context, name, kind, category string) (*store.Project, error) {
	list, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	catID := int64(-1) // the category asked for does not exist yet
	if category != "" {
		cats, err := s.store.ListCategories(ctx)
		if err != nil {
			return nil, err
		}
		for _, c := range cats {
			if strings.EqualFold(c.Name, category) {
				catID = c.ID
				break
			}
		}
	}
	key := nameKey(name)
	var found int64 // the oldest when several match (no category sent)
	for _, p := range list {
		if p.Kind != kind || nameKey(p.Name) != key {
			continue
		}
		if (category == "" || p.CategoryID == 0 || p.CategoryID == catID) && (found == 0 || p.ID < found) {
			found = p.ID
		}
	}
	if found == 0 {
		return nil, nil
	}
	return s.store.GetProject(ctx, found)
}

// byCode finds the product (or one-off order) a replace names by its code.
func (s *Service) byCode(ctx context.Context, code, kind string) (*store.Project, error) {
	var id int64
	if _, err := fmt.Sscanf(code, "P%d", &id); err != nil || id <= 0 || store.ProjectCode(id) != code {
		return nil, fail(CodeBadRequest, "replace %q: not a product code (like P0153)", code)
	}
	p, err := s.store.GetProject(ctx, id)
	if errors.Is(err, store.ErrProjectNotFound) {
		return nil, fail(CodeBadRequest, "replace %s: no such product on the farm (deleted?)", code)
	}
	if err != nil {
		return nil, err
	}
	if p.Kind != kind {
		if kind == store.ProjectOneOff {
			return nil, fail(CodeBadRequest, "replace %s: %s is a catalog product, not a one-off order", code, p.Name)
		}
		return nil, fail(CodeBadRequest, "replace %s: %s is a one-off order: send with one_off", code, p.Name)
	}
	return p, nil
}

// findOrder finds the one-off order (not deleted) with a shop order number.
func (s *Service) findOrder(ctx context.Context, order string) (*store.Project, error) {
	list, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	var found int64
	for _, p := range list {
		if p.Kind == store.ProjectOneOff && strings.EqualFold(p.OrderRef, order) && (found == 0 || p.ID > found) {
			found = p.ID
		}
	}
	if found == 0 {
		return nil, nil
	}
	return s.store.GetProject(ctx, found)
}

// linkParent links a one-off order to its catalog product: the one named by
// parent, else the one of the order's name, in the category sent. A link
// made before stays unless parent names another product.
func (s *Service) linkParent(ctx context.Context, p *store.Project, m Meta) (*ParentRef, string, error) {
	name := m.Parent
	if name == "" {
		name = m.Product
	}
	if p.ParentID != 0 && m.Parent == "" {
		par, err := s.store.GetProject(ctx, p.ParentID)
		if err != nil {
			return nil, "", nil // the product was deleted
		}
		return &ParentRef{ID: par.ID, Code: par.Code, Name: par.Name}, "", nil
	}
	par, err := s.findProject(ctx, name, store.ProjectPermanent, m.Category)
	if err != nil {
		return nil, "", err
	}
	if par == nil {
		if m.Parent != "" {
			return nil, fmt.Sprintf("parent %q: no such product in the catalog, the order is not linked", m.Parent), nil
		}
		return nil, "", nil
	}
	if par.ID != p.ParentID {
		if err := s.store.SetProjectParent(ctx, p.ID, par.ID); err != nil {
			return nil, "", err
		}
		p.ParentID = par.ID
		s.log.Info("one-off order linked to its product", "order", p.Code, "product", par.Code)
	}
	return &ParentRef{ID: par.ID, Code: par.Code, Name: par.Name}, "", nil
}

// category finds a category by name (case ignored) or creates it.
func (s *Service) category(ctx context.Context, name string) (store.Category, bool, error) {
	list, err := s.store.ListCategories(ctx)
	if err != nil {
		return store.Category{}, false, err
	}
	for _, c := range list {
		if strings.EqualFold(c.Name, name) {
			return c, false, nil
		}
	}
	c, err := s.store.CreateCategory(ctx, name)
	if err != nil {
		return c, false, fail(CodeBadRequest, "cannot create the category: %v", err)
	}
	return c, true, nil
}

// nameKey makes product names comparable: case, spaces, "_" and "-" ignored.
func nameKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '_' || r == '-' {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// targetPath is where a slicer project of the variant is stored.
func targetPath(variant, name string) string {
	n, err := projects.CleanName(name)
	if err != nil {
		return ""
	}
	if variant == "" {
		return "slicer/" + n
	}
	return "slicer/" + variant + "/" + n
}

func variantLabel(v string) string {
	if v == "" {
		return "main variant"
	}
	return v
}

// Copy saves a received part into a temporary file.
func Copy(dir, name string, r io.Reader) (Upload, error) {
	f, err := os.CreateTemp(dir, "intake-*")
	if err != nil {
		return Upload{}, err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return Upload{}, err
	}
	return Upload{Name: name, Path: f.Name()}, nil
}
