package store

import (
	"context"
	"time"
)

// QualityJob is an ended print for the failure and estimate reports.
type QualityJob struct {
	ID            int64
	PrinterID     string
	Name          string
	Start, End    time.Time
	Result        string // finished, failed, canceled, unknown
	Rejected      bool
	RejectReason  string
	StopReason    string
	PrinterReason string
	Source        string // farm, direct
	Model         string
	ProjectID     int64
	ProjectName   string // also of a deleted project
	PlateName     string
	EstTimeS      int64 // slicer estimate, 0 = unknown
	PrinterTimeS  int64 // print time the printer reported, 0 = none
	EndProgress   int   // -1 = unknown
	// Seen: start and end both seen by the farm (the wall time is real).
	Seen     bool
	Material string  // base material of the first filament ("" = unknown)
	EstG     float64 // slicer grams, all filaments
	UsedG    float64 // grams used (printer's or slicer's), -1 = unknown
	// PrinterG: every filament's use was measured by the printer.
	PrinterG bool
	PhotoID  int64 // the end-of-print photo, 0 = none
	// See CostJob.
	Pieces, Good int
	Kinds        []JobKind
	// BadShare is the part of a good print's material that was in things
	// found bad (0 = none), BadPartsReason what was wrong with the first.
	BadShare       float64
	BadPartsReason string
}

// QualityJobs lists the prints that ended in [from, to), oldest first.
func (s *Store) QualityJobs(ctx context.Context, from, to time.Time) ([]QualityJob, error) {
	kinds, err := s.kindReader(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT j.id, j.printer_id, j.name, j.started_at, j.ended_at, j.result,
		j.rejected_at != '', j.reject_reason, j.stop_reason, j.printer_reason, j.source, j.model, j.project_id,
		COALESCE(p.name, d.name, ''), j.plate_name, j.est_time_s, j.printer_time_s, j.end_progress,
		j.start_unseen = 0 AND j.end_unseen = 0 AND j.end_estimated = 0,
		COALESCE((SELECT CASE WHEN f.loaded_type != '' THEN f.loaded_type ELSE f.type END FROM job_filaments f
			WHERE f.job_id = j.id ORDER BY f.est_g DESC, f.filament LIMIT 1), ''),
		COALESCE((SELECT SUM(f.est_g) FROM job_filaments f WHERE f.job_id = j.id), 0),
		COALESCE((SELECT CASE WHEN MIN(f.used_g) < 0 THEN -1 ELSE SUM(f.used_g) END FROM job_filaments f WHERE f.job_id = j.id), -1),
		COALESCE((SELECT MIN(f.used_source = 'printer') FROM job_filaments f WHERE f.job_id = j.id), 0),
		COALESCE((SELECT MIN(m.id) FROM media m WHERE m.job_id = j.id AND m.kind = 'photo'), 0),
		j.pieces, j.good, j.kinds, j.task_id,
		COALESCE((SELECT SUM(b.share) FROM bad_parts b WHERE b.job_id = j.id), 0),
		COALESCE((SELECT b.reason FROM bad_parts b WHERE b.job_id = j.id ORDER BY b.id LIMIT 1), '')
		FROM print_jobs j
		LEFT JOIN projects p ON p.id = j.project_id
		LEFT JOIN deleted_projects d ON d.project_id = j.project_id
		WHERE j.ended_at != '' AND j.ended_at >= ? AND j.ended_at < ? ORDER BY j.ended_at, j.id`, ts(from), ts(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QualityJob{}
	for rows.Next() {
		var j QualityJob
		var a, b, kindText string
		var task int64
		if err := rows.Scan(&j.ID, &j.PrinterID, &j.Name, &a, &b, &j.Result, &j.Rejected, &j.RejectReason, &j.StopReason,
			&j.PrinterReason, &j.Source, &j.Model, &j.ProjectID, &j.ProjectName, &j.PlateName, &j.EstTimeS, &j.PrinterTimeS,
			&j.EndProgress, &j.Seen, &j.Material, &j.EstG, &j.UsedG, &j.PrinterG, &j.PhotoID,
			&j.Pieces, &j.Good, &kindText, &task, &j.BadShare, &j.BadPartsReason); err != nil {
			return nil, err
		}
		j.Kinds = kinds.read(kindText, task)
		j.Start, j.End = parseTS(a), parseTS(b)
		out = append(out, j)
	}
	return out, rows.Err()
}

// BadUnknownPrefix starts the reason of a task plate edit that took back a
// copy found bad whose printer is not known.
const BadUnknownPrefix = "came out bad, printer not known: "

// BadUnknown lists the reasons of the copies found bad in [from, to) whose
// printer is not known (task plate edits, see BadUnknownPrefix).
func (s *Store) BadUnknown(ctx context.Context, from, to time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT reason FROM task_plate_edits
		WHERE reason LIKE ? AND done_to < done_from AND at >= ? AND at < ? ORDER BY id`, BadUnknownPrefix+"%", ts(from), ts(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r[len(BadUnknownPrefix):])
	}
	return out, rows.Err()
}
