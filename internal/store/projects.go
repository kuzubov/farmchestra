package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Project kinds.
const (
	ProjectPermanent = "permanent" // kept in the catalog, printed again on request
	ProjectOneOff    = "one_off"   // made once (a custom order), archived afterwards
)

// Project is a print project: a folder with models, slicer projects and print
// files, plus where it may be printed.
type Project struct {
	ID     int64  `json:"id"`
	Code   string `json:"code"` // P0012
	Name   string `json:"name"`
	Folder string `json:"folder"` // folder name inside <data>/projects
	Kind   string `json:"kind"`
	// CategoryID is the product category, 0 = none.
	CategoryID int64    `json:"category_id"`
	Archived   bool     `json:"archived"`
	Notes      string   `json:"notes"`
	Tags       []string `json:"tags"`
	Allow      []string `json:"allow"` // group and printer ids
	Deny       []string `json:"deny"`
	Run        int      `json:"run"` // current run: how many times the project has been started
	// CoverPath is the picture a person chose (a file path inside the project
	// folder); "" = picked automatically.
	CoverPath string `json:"cover_path"`
	// ParentID is the catalog product a one-off order was made for, 0 = none.
	ParentID int64 `json:"parent_id"`
	// OrderRef is the shop's order number of a one-off order ("" = none): a
	// send with the same number goes to the same order.
	OrderRef  string    `json:"order_ref"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ProjectFile is a file of a project as last seen in its folder.
type ProjectFile struct {
	ID        int64           `json:"id"`
	ProjectID int64           `json:"project_id"`
	Path      string          `json:"path"` // relative to the project folder, forward slashes
	Kind      string          `json:"kind"`
	Size      int64           `json:"size"`
	ModTime   time.Time       `json:"mod_time"`
	Meta      json.RawMessage `json:"meta,omitempty"`
	Thumb     bool            `json:"thumb"`
	AddedAt   time.Time       `json:"added_at"`
	Copies    int             `json:"copies"` // prints of this file per run of the project
}

// ErrProjectNotFound is returned for an unknown project.
var ErrProjectNotFound = errors.New("project not found")

// ProjectCode is the short number of a project, used in its folder name.
func ProjectCode(id int64) string { return fmt.Sprintf("P%04d", id) }

func jsonList(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func parseList(s string) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

// NormalizeTags trims tags, drops empty ones and duplicates (ignoring case).
func NormalizeTags(tags []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || len(t) > 40 || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return out
}

// CreateProject stores a new project; folder is called with the new id and
// returns the folder name.
func (s *Store) CreateProject(ctx context.Context, p *Project, folder func(id int64) string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	p.Tags = NormalizeTags(p.Tags)
	res, err := tx.ExecContext(ctx, `INSERT INTO projects (name, folder, kind, category_id, archived, notes, allow, deny, parent_id, order_ref, created_at, updated_at)
		VALUES (?, '', ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`, p.Name, p.Kind, p.CategoryID, p.Notes, jsonList(p.Allow), jsonList(p.Deny), p.ParentID, p.OrderRef, ts(now), ts(now))
	if err != nil {
		return err
	}
	if p.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	p.Code = ProjectCode(p.ID)
	p.Folder = folder(p.ID)
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET folder = ? WHERE id = ?`, p.Folder, p.ID); err != nil {
		return err
	}
	if err := setTags(ctx, tx, p.ID, p.Tags); err != nil {
		return err
	}
	p.CreatedAt, p.UpdatedAt = now, now
	return tx.Commit()
}

func setTags(ctx context.Context, tx *sql.Tx, id int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_tags WHERE project_id = ?`, id); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_tags (project_id, tag) VALUES (?, ?)`, id, t); err != nil {
			return err
		}
	}
	return nil
}

// UpdateProject saves name, folder, kind, archived, notes, tags, allow and deny.
func (s *Store) UpdateProject(ctx context.Context, p *Project) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p.Tags = NormalizeTags(p.Tags)
	p.UpdatedAt = time.Now()
	res, err := tx.ExecContext(ctx, `UPDATE projects SET name = ?, folder = ?, kind = ?, category_id = ?, archived = ?, notes = ?,
		allow = ?, deny = ?, cover = ?, parent_id = ?, order_ref = ?, updated_at = ? WHERE id = ?`, p.Name, p.Folder, p.Kind, p.CategoryID, p.Archived, p.Notes,
		jsonList(p.Allow), jsonList(p.Deny), p.CoverPath, p.ParentID, p.OrderRef, ts(p.UpdatedAt), p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrProjectNotFound
	}
	if err := setTags(ctx, tx, p.ID, p.Tags); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchProject marks a project as changed now (files added or removed).
func (s *Store) TouchProject(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE projects SET updated_at = ? WHERE id = ?`, ts(time.Now()), id)
	return err
}

// How a project was deleted, kept in deleted_projects.
const (
	DeletedByHand  = "manual"          // a person deleted it
	DeletedOneOff  = "one_off_cleanup" // printed one-off product, deleted after the keep time
	deletedNotKept = ""                // a project that never got going (failed creation): no record
)

// DeletedProject is the record a printed project leaves when it is deleted.
type DeletedProject struct {
	ProjectID int64     `json:"project_id"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Category  string    `json:"category,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	DeletedAt time.Time `json:"deleted_at"`
	How       string    `json:"how"`
	Jobs      int       `json:"jobs"`
	Tasks     int       `json:"tasks"`
	ParentID  int64     `json:"parent_id,omitempty"`
	OrderRef  string    `json:"order_ref,omitempty"`
}

// DeleteProject removes a project with its file records, tags and queue tasks.
// Its print jobs stay; when there are any, a deleted_projects record says what
// the project was and how it was deleted (DeletedByHand or DeletedOneOff).
func (s *Store) DeleteProject(ctx context.Context, id int64, how string) error {
	p, err := s.GetProject(ctx, id)
	if err != nil {
		return err
	}
	category := s.CategoryName(ctx, p.CategoryID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var jobs, tasks int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM print_jobs WHERE project_id = ?`, id).Scan(&jobs); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE project_id = ?`, id).Scan(&tasks); err != nil {
		return err
	}
	if jobs > 0 && how != deletedNotKept {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO deleted_projects
			(project_id, code, name, kind, category, created_at, deleted_at, how, jobs, tasks, parent_id, order_ref) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, p.Code, p.Name, p.Kind, category, ts(p.CreatedAt), ts(time.Now()), how, jobs, tasks, p.ParentID, p.OrderRef); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrProjectNotFound
	}
	return tx.Commit()
}

// DropNewProject removes a project whose creation failed (no record kept).
func (s *Store) DropNewProject(ctx context.Context, id int64) error {
	return s.DeleteProject(ctx, id, deletedNotKept)
}

// DeletedProjects returns the records of deleted printed projects, newest first.
func (s *Store) DeletedProjects(ctx context.Context) ([]DeletedProject, error) {
	return s.deletedProjects(ctx, ``)
}

// DeletedOrders returns the records of deleted one-off orders made for a
// product, newest first.
func (s *Store) DeletedOrders(ctx context.Context, parentID int64) ([]DeletedProject, error) {
	return s.deletedProjects(ctx, `WHERE parent_id = ?`, parentID)
}

func (s *Store) deletedProjects(ctx context.Context, where string, args ...any) ([]DeletedProject, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project_id, code, name, kind, category, created_at, deleted_at, how, jobs, tasks, parent_id, order_ref
		FROM deleted_projects `+where+` ORDER BY deleted_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeletedProject{}
	for rows.Next() {
		var d DeletedProject
		var created, deleted string
		if err := rows.Scan(&d.ProjectID, &d.Code, &d.Name, &d.Kind, &d.Category, &created, &deleted, &d.How, &d.Jobs, &d.Tasks, &d.ParentID, &d.OrderRef); err != nil {
			return nil, err
		}
		d.CreatedAt, d.DeletedAt = parseTS(created), parseTS(deleted)
		out = append(out, d)
	}
	return out, rows.Err()
}

const projectCols = `id, name, folder, kind, category_id, archived, notes, allow, deny, run, cover, parent_id, order_ref, created_at, updated_at`

func scanProject(r scanner) (Project, error) {
	var p Project
	var allow, deny, created, updated string
	err := r.Scan(&p.ID, &p.Name, &p.Folder, &p.Kind, &p.CategoryID, &p.Archived, &p.Notes, &allow, &deny, &p.Run, &p.CoverPath, &p.ParentID, &p.OrderRef, &created, &updated)
	p.Code = ProjectCode(p.ID)
	p.Allow, p.Deny = parseList(allow), parseList(deny)
	p.CreatedAt, p.UpdatedAt = parseTS(created), parseTS(updated)
	p.Tags = []string{}
	return p, err
}

// GetProject returns one project with its tags.
func (s *Store) GetProject(ctx context.Context, id int64) (*Project, error) {
	p, err := scanProject(s.db.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	tags, err := s.projectTags(ctx)
	if err != nil {
		return nil, err
	}
	if t := tags[p.ID]; t != nil {
		p.Tags = t
	}
	return &p, nil
}

// SetProjectParent links a one-off order to the catalog product it was made
// for (0 = no link); a deleted order keeps the link in its record.
func (s *Store) SetProjectParent(ctx context.Context, id, parentID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET parent_id = ? WHERE id = ?`, parentID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = s.db.ExecContext(ctx, `UPDATE deleted_projects SET parent_id = ? WHERE project_id = ?`, parentID, id)
	}
	return err
}

// Orders returns the one-off orders (not deleted) made for a product.
func (s *Store) Orders(ctx context.Context, parentID int64) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectCols+` FROM projects WHERE parent_id = ? ORDER BY id DESC`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListProjects returns all projects with their tags, most recently changed first.
func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectCols+` FROM projects ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tags, err := s.projectTags(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if t := tags[out[i].ID]; t != nil {
			out[i].Tags = t
		}
	}
	return out, nil
}

func (s *Store) projectTags(ctx context.Context) (map[int64][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project_id, tag FROM project_tags ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var t string
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = append(out[id], t)
	}
	return out, rows.Err()
}

// TagCount is a tag with the number of projects that carry it.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// ProjectTags lists all tags in use, most used first.
func (s *Store) ProjectTags(ctx context.Context) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT MIN(tag), COUNT(*) FROM project_tags
		GROUP BY tag COLLATE NOCASE ORDER BY COUNT(*) DESC, MIN(tag) COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var t TagCount
		if err := rows.Scan(&t.Tag, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

const fileCols = `id, project_id, path, kind, size, mod_time, meta, thumb, added_at, copies`

// ProjectFiles returns the files of one project (0 = of all projects), by path.
func (s *Store) ProjectFiles(ctx context.Context, projectID int64) ([]ProjectFile, error) {
	q := `SELECT ` + fileCols + ` FROM project_files`
	args := []any{}
	if projectID > 0 {
		q += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY project_id, path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectFile{}
	for rows.Next() {
		var f ProjectFile
		var mod, added, meta string
		if err := rows.Scan(&f.ID, &f.ProjectID, &f.Path, &f.Kind, &f.Size, &mod, &meta, &f.Thumb, &added, &f.Copies); err != nil {
			return nil, err
		}
		f.ModTime, f.AddedAt = parseTS(mod), parseTS(added)
		if meta != "" {
			f.Meta = json.RawMessage(meta)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SaveProjectFile inserts or updates the record of a file (by project and path).
func (s *Store) SaveProjectFile(ctx context.Context, f *ProjectFile) error {
	if f.AddedAt.IsZero() {
		f.AddedAt = time.Now()
	}
	err := s.db.QueryRowContext(ctx, `INSERT INTO project_files (project_id, path, kind, size, mod_time, meta, thumb, added_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project_id, path) DO UPDATE SET kind = excluded.kind, size = excluded.size,
			mod_time = excluded.mod_time, meta = excluded.meta, thumb = excluded.thumb
		RETURNING id`, f.ProjectID, f.Path, f.Kind, f.Size, ts(f.ModTime), string(f.Meta), f.Thumb, ts(f.AddedAt)).Scan(&f.ID)
	return err
}

// SetFileCopies sets how many copies of a print file one run needs.
func (s *Store) SetFileCopies(ctx context.Context, projectID, fileID int64, copies int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE project_files SET copies = ? WHERE id = ? AND project_id = ?`,
		copies, fileID, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrProjectNotFound
	}
	return nil
}

// SetFileReplaced records that a file took the place of another one.
func (s *Store) SetFileReplaced(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE project_files SET replaced_at = ? WHERE id = ?`, ts(at), id)
	return err
}

// DeleteProjectFile removes the record of a file.
func (s *Store) DeleteProjectFile(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_files WHERE id = ?`, id)
	return err
}

// NewProjectRun starts the next run of a project and returns its number.
func (s *Store) NewProjectRun(ctx context.Context, id int64) (int, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE projects SET run = run + 1, updated_at = ? WHERE id = ?`,
		ts(time.Now()), id); err != nil {
		return 0, err
	}
	var run int
	err := s.db.QueryRowContext(ctx, `SELECT run FROM projects WHERE id = ?`, id).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrProjectNotFound
	}
	return run, err
}

// ProjectRunJob is one print job of a project file in one run.
type ProjectRunJob struct {
	Run       int       `json:"run"`
	FileID    int64     `json:"file_id"`
	JobID     int64     `json:"job_id"`
	PrinterID string    `json:"printer_id"`
	Result    string    `json:"result"` // "" while printing, finished, failed, canceled, unknown
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
}

// ProjectRunJobs returns the print jobs of a project, oldest first.
func (s *Store) ProjectRunJobs(ctx context.Context, projectID int64) ([]ProjectRunJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project_run, project_file_id, id, printer_id, result, started_at, ended_at
		FROM print_jobs WHERE project_id = ? AND project_file_id > 0 ORDER BY id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectRunJob
	for rows.Next() {
		var j ProjectRunJob
		var started, ended string
		if err := rows.Scan(&j.Run, &j.FileID, &j.JobID, &j.PrinterID, &j.Result, &started, &ended); err != nil {
			return nil, err
		}
		j.StartedAt, j.EndedAt = parseTS(started), parseTS(ended)
		out = append(out, j)
	}
	return out, rows.Err()
}
