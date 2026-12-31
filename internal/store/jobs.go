package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Job is one print on one printer.
type Job struct {
	ID        int64     `json:"id"`
	PrinterID string    `json:"printer_id"`
	Name      string    `json:"name"`
	File      string    `json:"file"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	Result    string    `json:"result"` // "", finished, failed
	// Snapshot: size of every video file on the printer when the job started
	// (path -> bytes); nil when the start was not observed.
	Snapshot map[string]int64 `json:"-"`
	Cleanup  string           `json:"cleanup"` // what was done after the print
	// Attention is what the printer asked for at the end (warnings); kept in Cleanup.
	Attention string  `json:"-"`
	Media     []Media `json:"media"`
	// The project file the farm sent for this print (0 = started elsewhere).
	ProjectID     int64 `json:"project_id,omitempty"`
	ProjectFileID int64 `json:"project_file_id,omitempty"`
	ProjectRun    int   `json:"project_run,omitempty"`
	// Timelapse: the farm asked the printer to record one.
	Timelapse bool `json:"timelapse"`
	// The queue task and plate this print was for (set when the job starts;
	// read back with JobTask).
	TaskID    int64 `json:"-"`
	TaskPlate int   `json:"-"`
	// TaskPieces are the pieces on the plate of a serial task (0 = ordinary).
	TaskPieces int `json:"-"`
	// TaskKinds are the pieces of every kind on the plate of a mixed task.
	TaskKinds []int `json:"-"`
	// TaskKindG are the grams of one piece of every kind.
	TaskKindG []float64 `json:"-"`
	// StopReason is why a person stopped the print (result canceled).
	StopReason string `json:"stop_reason,omitempty"`
	// PrinterReason is what the printer reported when it stopped the print itself.
	PrinterReason string `json:"printer_reason,omitempty"`
	// RejectedAt is set when a person found a finished print bad (RejectReason
	// says why); the result stays what the printer reported.
	RejectedAt time.Time `json:"rejected_at,omitzero"`
	// BadParts are the things of the print found bad; the rest is good (ListJobsPage).
	BadParts     []BadParts `json:"bad_parts,omitempty"`
	RejectReason string     `json:"reject_reason,omitempty"`
	// Source tells who started the print: SourceFarm or SourceDirect.
	Source string `json:"source"`
	// StartUnseen: the print was already running when the server first saw the
	// printer (server or printer was off): StartedAt is when it was found.
	StartUnseen bool `json:"start_unseen,omitempty"`
	// StartEstimated: the start was not seen, and StartedAt is worked out from
	// what the printer says of its progress.
	StartEstimated bool `json:"start_estimated,omitempty"`
	// EndUnseen: the print ended while the server did not see the printer:
	// EndedAt is when that was found.
	EndUnseen bool `json:"end_unseen,omitempty"`
	// EndEstimated: the print ended while the farm server was off and the
	// printer was not seen again before it was closed: EndedAt is the start
	// plus the slicer's time and the filament used is the slicer's estimate.
	EndEstimated bool `json:"end_estimated,omitempty"`
}

// Job sources.
const (
	// SourceFarm: the farm sent the file and started the print.
	SourceFarm = "farm"
	// SourceDirect: started at the printer or sent from a slicer, past the farm.
	SourceDirect = "direct"
)

// JobLink is what the farm knows about a print it sent: the project file, the
// project run or the queue task and plate, and where the file went.
type JobLink struct {
	ProjectID int64
	FileID    int64
	Run       int   // project run (0 for a queue print)
	TaskID    int64 // queue task (0 when sent from the project page)
	Plate     int
	Pieces    int       // pieces on the plate of a serial task (0 = an ordinary print)
	Kinds     []int     // of them, of every kind of a mixed task
	KindG     []float64 // grams of one piece of every kind
	Path      string    // file on the printer
	Timelapse bool
	// Plan is what the slicer expects of the print (nil when unknown).
	Plan *JobPlan
	// Picture is the sliced print as the person who started it saw it (PNG).
	Picture []byte
}

// Media is a file collected from a printer and kept by the server.
type Media struct {
	ID        int64     `json:"id"`
	PrinterID string    `json:"printer_id"`
	JobID     int64     `json:"job_id,omitempty"`
	Kind      string    `json:"kind"` // video, timelapse
	Name      string    `json:"name"`
	Source    string    `json:"source"` // path on the printer
	Path      string    `json:"-"`      // local file
	RelPath   string    `json:"path"`   // inside the media folder, forward slashes
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// StartJob records a new job.
func (s *Store) StartJob(ctx context.Context, j *Job) error {
	var snap []byte
	if j.Snapshot != nil {
		snap, _ = json.Marshal(j.Snapshot)
	}
	kinds, err := s.newJobKinds(ctx, j)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO print_jobs (printer_id, name, file, started_at, snapshot, project_id, project_file_id, project_run, timelapse, task_id, task_plate, pieces, kinds, source, start_unseen, project_path)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE((SELECT path FROM project_files WHERE id = ?), ''))`, j.PrinterID, j.Name, j.File, ts(j.StartedAt), nullable(snap), j.ProjectID, j.ProjectFileID, j.ProjectRun, j.Timelapse,
		j.TaskID, j.TaskPlate, j.TaskPieces, kinds, j.Source, j.StartUnseen, j.ProjectFileID)
	if err != nil {
		return err
	}
	j.ID, err = res.LastInsertId()
	return err
}

// OpenJob returns the unfinished job of a printer, if any.
func (s *Store) OpenJob(ctx context.Context, printerID string) (*Job, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, printer_id, name, file, started_at, ended_at, result, snapshot, cleanup, project_id, project_file_id, project_run, timelapse, stop_reason, printer_reason, source, start_unseen, start_estimated, end_unseen, rejected_at, reject_reason, end_estimated
		FROM print_jobs WHERE printer_id = ? AND ended_at = '' ORDER BY id DESC LIMIT 1`, printerID)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return j, err
}

type scanner interface{ Scan(...any) error }

func scanJob(r scanner) (*Job, error) {
	var j Job
	var started, ended, rejected string
	var snap sql.NullString
	if err := r.Scan(&j.ID, &j.PrinterID, &j.Name, &j.File, &started, &ended, &j.Result, &snap, &j.Cleanup, &j.ProjectID, &j.ProjectFileID, &j.ProjectRun, &j.Timelapse, &j.StopReason, &j.PrinterReason, &j.Source, &j.StartUnseen, &j.StartEstimated, &j.EndUnseen,
		&rejected, &j.RejectReason, &j.EndEstimated); err != nil {
		return nil, err
	}
	j.StartedAt, j.EndedAt, j.RejectedAt = parseTS(started), parseTS(ended), parseTS(rejected)
	if snap.Valid && snap.String != "" {
		_ = json.Unmarshal([]byte(snap.String), &j.Snapshot)
	}
	j.Media = []Media{}
	return &j, nil
}

// SetJobStart sets the start of a print that was not seen to where it is
// estimated. A print before it that was closed as "unknown" when this one was
// found had ended by then.
func (s *Store) SetJobStart(ctx context.Context, id int64, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET started_at = ?, start_estimated = 1 WHERE id = ?`, ts(at), id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET ended_at = ? WHERE id < ? AND result = 'unknown' AND ended_at > ? AND started_at < ?
		AND printer_id = (SELECT printer_id FROM print_jobs WHERE id = ?)`, ts(at), id, ts(at), ts(at), id)
	return err
}

// EndJob closes a job; file replaces the stored file name when not empty.
func (s *Store) EndJob(ctx context.Context, id int64, result, file string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET ended_at = ?, result = ?,
		file = CASE WHEN ? <> '' THEN ? ELSE file END WHERE id = ?`, ts(at), result, file, file, id)
	return err
}

// SetJobCleanup records what was done after the print.
func (s *Store) SetJobCleanup(ctx context.Context, id int64, cleanup string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET cleanup = ? WHERE id = ?`, cleanup, id)
	return err
}

// SetJobFileLeft records a print file the cleanup must still delete ("" = none).
func (s *Store) SetJobFileLeft(ctx context.Context, id int64, file string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET file_left = ? WHERE id = ?`, file, id)
	return err
}

// LeftFile is a print file a job's cleanup still has to delete.
type LeftFile struct {
	JobID     int64
	PrinterID string
	Name      string // job name
	File      string // path on the printer (/data/... = inside a 3MF: found by Name)
	Cleanup   string // the cleanup note so far
}

// LeftFiles returns the print files the cleanup could not delete yet.
func (s *Store) LeftFiles(ctx context.Context) ([]LeftFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, printer_id, name, file_left, cleanup FROM print_jobs WHERE file_left <> '' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeftFile
	for rows.Next() {
		var l LeftFile
		if err := rows.Scan(&l.JobID, &l.PrinterID, &l.Name, &l.File, &l.Cleanup); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// PendingCleanups returns the jobs ended since the given time whose after-print
// cleanup has not run (the server stopped before it). Jobs with an unknown
// result were closed by the farm, not by the printer: nothing to clean up.
func (s *Store) PendingCleanups(ctx context.Context, since time.Time) ([]*Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, printer_id, name, file, started_at, ended_at, result, snapshot, cleanup,
		project_id, project_file_id, project_run, timelapse, stop_reason, printer_reason, source, start_unseen, start_estimated, end_unseen, rejected_at, reject_reason, end_estimated FROM print_jobs
		WHERE ended_at <> '' AND ended_at >= ? AND cleanup = '' AND result <> 'unknown' ORDER BY id`, ts(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// ListJobs returns the newest jobs first with their media; printerID may be empty.
func (s *Store) ListJobs(ctx context.Context, printerID string, limit int) ([]*Job, error) {
	return s.ListJobsPage(ctx, printerID, limit, 0)
}

// CountJobs returns how many jobs there are (of one printer, or all).
func (s *Store) CountJobs(ctx context.Context, printerID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM print_jobs WHERE ? = '' OR printer_id = ?`, printerID, printerID).Scan(&n)
	return n, err
}

// ListJobsPage returns jobs newest first, skipping the first offset.
func (s *Store) ListJobsPage(ctx context.Context, printerID string, limit, offset int) ([]*Job, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT id, printer_id, name, file, started_at, ended_at, result, snapshot, cleanup, project_id, project_file_id, project_run, timelapse, stop_reason, printer_reason, source, start_unseen, start_estimated, end_unseen, rejected_at, reject_reason, end_estimated FROM print_jobs`
	args := []any{}
	if printerID != "" {
		q += ` WHERE printer_id = ?`
		args = append(args, printerID)
	}
	q += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	jobs := []*Job{}
	byID := map[int64]*Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		jobs = append(jobs, j)
		byID[j.ID] = j
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(jobs) == 0 {
		return jobs, err
	}
	media, err := s.ListMedia(ctx, printerID, 0, 5000)
	if err != nil {
		return nil, err
	}
	for _, m := range media {
		if j := byID[m.JobID]; j != nil {
			j.Media = append(j.Media, m)
		}
	}
	ids := make([]int64, len(jobs))
	for i, j := range jobs {
		ids[i] = j.ID
	}
	bad, err := s.JobBadParts(ctx, ids)
	for _, j := range jobs {
		j.BadParts = bad[j.ID]
	}
	return jobs, err
}

// AddMedia records a collected file.
func (s *Store) AddMedia(ctx context.Context, m *Media) error {
	var job any
	if m.JobID > 0 {
		job = m.JobID
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO media (printer_id, job_id, kind, name, source, path, size, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, m.PrinterID, job, m.Kind, m.Name, m.Source, s.relMedia(m.Path), m.Size, ts(m.CreatedAt))
	if err != nil {
		return err
	}
	m.ID, err = res.LastInsertId()
	return err
}

const mediaCols = `id, printer_id, COALESCE(job_id, 0), kind, name, source, path, size, created_at`

func (s *Store) scanMedia(r scanner) (Media, error) {
	var m Media
	var created string
	err := r.Scan(&m.ID, &m.PrinterID, &m.JobID, &m.Kind, &m.Name, &m.Source, &m.Path, &m.Size, &created)
	m.CreatedAt = parseTS(created)
	m.RelPath = m.Path
	if m.Path != "" && !filepath.IsAbs(m.Path) && s.mediaDir != "" {
		m.Path = filepath.Join(s.mediaDir, filepath.FromSlash(m.Path))
	}
	return m, err
}

// relMedia turns a file path inside the media folder into the stored form:
// relative, with forward slashes. Paths outside the folder are kept absolute.
func (s *Store) relMedia(p string) string {
	if s.mediaDir == "" || p == "" {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	rel, err := filepath.Rel(s.mediaDir, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return abs
	}
	return filepath.ToSlash(rel)
}

// legacyMedia returns the stored form of a path written by an older version
// (absolute, or relative to the working folder), or "" when p needs no change.
func (s *Store) legacyMedia(p string) string {
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		if _, err := os.Stat(filepath.Join(s.mediaDir, filepath.FromSlash(p))); err == nil {
			return "" // already relative to the media folder
		}
		if _, err := os.Stat(p); err != nil {
			return "" // unknown: leave as is
		}
	}
	if rel := s.relMedia(p); rel != p && !filepath.IsAbs(rel) {
		return rel
	}
	return ""
}

// UseMediaDir sets the media folder and rewrites media paths stored by older
// versions to be relative to it, so the data folder can be moved later.
func (s *Store) UseMediaDir(ctx context.Context, dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	s.mediaDir = abs
	rows, err := s.db.QueryContext(ctx, `SELECT id, path FROM media`)
	if err != nil {
		return err
	}
	fix := map[int64]string{}
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			rows.Close()
			return err
		}
		if rel := s.legacyMedia(p); rel != "" {
			fix[id] = rel
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, p := range fix {
		if _, err := s.db.ExecContext(ctx, `UPDATE media SET path = ? WHERE id = ?`, p, id); err != nil {
			return err
		}
	}
	return nil
}

// ListMedia returns media, newest first. jobID 0 = any; -1 = not linked to a job.
func (s *Store) ListMedia(ctx context.Context, printerID string, jobID int64, limit int) ([]Media, error) {
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT ` + mediaCols + ` FROM media WHERE 1 = 1`
	args := []any{}
	if printerID != "" {
		q += ` AND printer_id = ?`
		args = append(args, printerID)
	}
	switch {
	case jobID > 0:
		q += ` AND job_id = ?`
		args = append(args, jobID)
	case jobID < 0:
		q += ` AND job_id IS NULL`
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Media{}
	for rows.Next() {
		m, err := s.scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetMedia returns one media record.
func (s *Store) GetMedia(ctx context.Context, id int64) (*Media, error) {
	m, err := s.scanMedia(s.db.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM media WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// BedJob is a print waiting to be taken off the bed of a printer.
type BedJob struct {
	PrinterID string
	JobID     int64
	Name      string
	Result    string
	Since     time.Time
	// PrinterReason: what the printer said when it stopped the print itself.
	PrinterReason string
}

// SetBedJob records the print on the bed of a printer.
func (s *Store) SetBedJob(ctx context.Context, b BedJob) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO printer_bed (printer_id, job_id, name, result, since, printer_reason) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(printer_id) DO UPDATE SET job_id = excluded.job_id, name = excluded.name, result = excluded.result,
			since = excluded.since, printer_reason = excluded.printer_reason`,
		b.PrinterID, b.JobID, b.Name, b.Result, b.Since.UTC().Format(time.RFC3339Nano), b.PrinterReason)
	return err
}

// ClearBedJob forgets the print on the bed of a printer.
func (s *Store) ClearBedJob(ctx context.Context, printerID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM printer_bed WHERE printer_id = ?`, printerID)
	return err
}

// BedJobs lists the prints waiting to be taken off the bed.
func (s *Store) BedJobs(ctx context.Context) ([]BedJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, job_id, name, result, since, printer_reason FROM printer_bed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BedJob
	for rows.Next() {
		var b BedJob
		var since string
		if err := rows.Scan(&b.PrinterID, &b.JobID, &b.Name, &b.Result, &since, &b.PrinterReason); err != nil {
			return nil, err
		}
		b.Since, _ = time.Parse(time.RFC3339Nano, since)
		out = append(out, b)
	}
	return out, rows.Err()
}

// SetJobPrinterReason records what the printer said when it stopped a print.
func (s *Store) SetJobPrinterReason(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET printer_reason = ? WHERE id = ?`, reason, id)
	return err
}

// SetJobStopReason records why a print was stopped, as confirmed by a person.
func (s *Store) SetJobStopReason(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET stop_reason = ? WHERE id = ?`, reason, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetJobEndEstimated marks a job closed by an estimate (see Job.EndEstimated).
func (s *Store) SetJobEndEstimated(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET end_unseen = 1, end_estimated = 1 WHERE id = ?`, id)
	return err
}

// OpenJobs returns the unfinished jobs of all printers.
func (s *Store) OpenJobs(ctx context.Context) ([]*Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, printer_id, name, file, started_at, ended_at, result, snapshot, cleanup,
		project_id, project_file_id, project_run, timelapse, stop_reason, printer_reason, source, start_unseen, start_estimated, end_unseen, rejected_at, reject_reason, end_estimated
		FROM print_jobs WHERE ended_at = '' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// LastJob returns the newest job of a printer, nil when it has none.
func (s *Store) LastJob(ctx context.Context, printerID string) (*Job, error) {
	j, err := scanJob(s.db.QueryRowContext(ctx, `SELECT id, printer_id, name, file, started_at, ended_at, result, snapshot, cleanup,
		project_id, project_file_id, project_run, timelapse, stop_reason, printer_reason, source, start_unseen, start_estimated, end_unseen, rejected_at, reject_reason, end_estimated
		FROM print_jobs WHERE printer_id = ? ORDER BY id DESC LIMIT 1`, printerID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return j, err
}

// CorrectEstimatedEnd sets the result the printer reported later for a job
// closed as finished by an estimate: a queue plate it counted is taken back.
func (s *Store) CorrectEstimatedEnd(ctx context.Context, id int64, result string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	var task int64
	var plate, counted int
	if err := tx.QueryRowContext(ctx, `SELECT result, task_id, task_plate, `+jobCounted+` FROM print_jobs WHERE id = ?`, id).
		Scan(&old, &task, &plate, &counted); err != nil {
		return err
	}
	if old == "finished" && result != "finished" && task > 0 {
		if err := addJob(ctx, tx, id, task, plate, -counted); err != nil {
			return err
		}
		if err := clearJobKinds(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE print_jobs SET result = ?, good = CASE WHEN ? = 'finished' THEN good ELSE 0 END WHERE id = ?`, result, result, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if task > 0 {
		return s.settleTask(ctx, task)
	}
	return nil
}

// SetJobEndUnseen marks that the end of a job was not seen when it happened.
func (s *Store) SetJobEndUnseen(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE print_jobs SET end_unseen = 1 WHERE id = ?`, id)
	return err
}

// GetJob returns one job.
func (s *Store) GetJob(ctx context.Context, id int64) (*Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, `SELECT id, printer_id, name, file, started_at, ended_at, result, snapshot, cleanup,
		project_id, project_file_id, project_run, timelapse, stop_reason, printer_reason, source, start_unseen, start_estimated, end_unseen, rejected_at, reject_reason, end_estimated FROM print_jobs WHERE id = ?`, id))
}
