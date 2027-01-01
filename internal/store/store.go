// Package store persists printers and events in SQLite.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
	// mediaDir is the folder media paths are stored relative to, so the data
	// folder can be moved without rewriting the records.
	mediaDir string
}

// migrations are applied in order; the index+1 is stored in PRAGMA user_version.
var migrations = []string{
	`CREATE TABLE printers (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		brand      TEXT NOT NULL,
		model      TEXT NOT NULL DEFAULT '',
		host       TEXT NOT NULL,
		serial     TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE printer_events (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		ts         TEXT NOT NULL,
		kind       TEXT NOT NULL,
		message    TEXT NOT NULL,
		data       TEXT
	);
	CREATE INDEX idx_events_printer_ts ON printer_events(printer_id, ts);`,
	// Network identity learned from the printer itself (serial, last IP, MAC).
	`CREATE TABLE printer_identity (
		printer_id  TEXT PRIMARY KEY,
		serial      TEXT NOT NULL DEFAULT '',
		ip          TEXT NOT NULL DEFAULT '',
		mac         TEXT NOT NULL DEFAULT '',
		config_host TEXT NOT NULL DEFAULT '',
		model       TEXT NOT NULL DEFAULT '',
		firmware    TEXT NOT NULL DEFAULT '',
		updated_at  TEXT NOT NULL
	);`,
	// Human-readable printer number for stickers, independent from the internal id.
	`ALTER TABLE printers ADD COLUMN label TEXT NOT NULL DEFAULT '';`,
	// Farm-wide importance of printer error codes, set by the user.
	`CREATE TABLE hms_rules (
		code       TEXT PRIMARY KEY,
		level      TEXT NOT NULL,
		note       TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL
	);`,
	// Print jobs seen on the printers, and media (videos) collected from them.
	`CREATE TABLE print_jobs (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		name       TEXT NOT NULL DEFAULT '',
		file       TEXT NOT NULL DEFAULT '',
		started_at TEXT NOT NULL,
		ended_at   TEXT NOT NULL DEFAULT '',
		result     TEXT NOT NULL DEFAULT '',
		snapshot   TEXT,
		cleanup    TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_jobs_printer ON print_jobs(printer_id, id);
	CREATE TABLE media (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		job_id     INTEGER,
		kind       TEXT NOT NULL,
		name       TEXT NOT NULL,
		source     TEXT NOT NULL DEFAULT '',
		path       TEXT NOT NULL,
		size       INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL
	);
	CREATE INDEX idx_media_job ON media(job_id);
	CREATE INDEX idx_media_printer ON media(printer_id, id);`,
	// Per printer: persistent camera recording policy and measured transfer speed.
	`ALTER TABLE printers ADD COLUMN recording TEXT NOT NULL DEFAULT 'off';
	ALTER TABLE printers ADD COLUMN transfer_bps INTEGER NOT NULL DEFAULT 0;`,
	// Printers are managed from the web UI: the database is the list of printers.
	`ALTER TABLE printers ADD COLUMN access_code TEXT NOT NULL DEFAULT '';
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	// Printer groups made by the user (groups by model and "all" are computed).
	`CREATE TABLE printer_groups (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
		created_at TEXT NOT NULL
	);
	CREATE TABLE printer_group_members (
		group_id   TEXT NOT NULL REFERENCES printer_groups(id) ON DELETE CASCADE,
		printer_id TEXT NOT NULL,
		PRIMARY KEY (group_id, printer_id)
	);`,
	// Print projects: a folder each in <data>/projects, files indexed from it.
	`CREATE TABLE projects (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL,
		folder     TEXT NOT NULL,
		kind       TEXT NOT NULL DEFAULT 'permanent',
		archived   INTEGER NOT NULL DEFAULT 0,
		notes      TEXT NOT NULL DEFAULT '',
		allow      TEXT NOT NULL DEFAULT '[]',
		deny       TEXT NOT NULL DEFAULT '[]',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE project_tags (
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		tag        TEXT NOT NULL,
		PRIMARY KEY (project_id, tag)
	);
	CREATE INDEX idx_project_tags_tag ON project_tags(tag COLLATE NOCASE);
	CREATE TABLE project_files (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		path       TEXT NOT NULL,
		kind       TEXT NOT NULL,
		size       INTEGER NOT NULL,
		mod_time   TEXT NOT NULL,
		meta       TEXT NOT NULL DEFAULT '',
		thumb      INTEGER NOT NULL DEFAULT 0,
		added_at   TEXT NOT NULL,
		UNIQUE (project_id, path)
	);`,
	// Print jobs sent by the farm remember the project file they came from.
	`ALTER TABLE print_jobs ADD COLUMN project_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN project_file_id INTEGER NOT NULL DEFAULT 0;
	CREATE INDEX idx_jobs_project ON print_jobs(project_id, id);`,
	// Prints waiting to be taken off the bed (one per printer).
	`CREATE TABLE printer_bed (
		printer_id TEXT PRIMARY KEY,
		job_id     INTEGER NOT NULL,
		name       TEXT NOT NULL,
		result     TEXT NOT NULL,
		since      TEXT NOT NULL
	);`,
	// Project runs: each "print the project again" is a new run; jobs belong to one.
	`ALTER TABLE projects ADD COLUMN run INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE print_jobs ADD COLUMN project_run INTEGER NOT NULL DEFAULT 0;
	UPDATE print_jobs SET project_run = 1 WHERE project_id > 0;`,
	// How many copies of a print file one run of the project needs.
	`ALTER TABLE project_files ADD COLUMN copies INTEGER NOT NULL DEFAULT 1;`,
	// Whether a timelapse was asked for when the farm started the print.
	`ALTER TABLE print_jobs ADD COLUMN timelapse INTEGER NOT NULL DEFAULT 0;`,
	// Why a person stopped the print.
	`ALTER TABLE print_jobs ADD COLUMN stop_reason TEXT NOT NULL DEFAULT '';`,
	// What the printer said when it stopped a print itself.
	`ALTER TABLE print_jobs ADD COLUMN printer_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE printer_bed ADD COLUMN printer_reason TEXT NOT NULL DEFAULT '';`,
	// Product categories (shop-like, one level); every project is in at most one.
	`CREATE TABLE categories (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
		position   INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL
	);
	ALTER TABLE projects ADD COLUMN category_id INTEGER NOT NULL DEFAULT 0;`,
	// The print queue: a task is a variant of a product to print (its plates,
	// each a number of times); jobs sent from the queue name the task and plate.
	`CREATE TABLE tasks (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		variant    TEXT NOT NULL DEFAULT '',
		name       TEXT NOT NULL DEFAULT '',
		sets       INTEGER NOT NULL DEFAULT 1,
		colors     TEXT NOT NULL DEFAULT 'file',
		status     TEXT NOT NULL DEFAULT 'active',
		position   INTEGER NOT NULL DEFAULT 0,
		notes      TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		done_at    TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE task_plates (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		plate   INTEGER NOT NULL,
		copies  INTEGER NOT NULL DEFAULT 1,
		done    INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (task_id, plate)
	);
	ALTER TABLE print_jobs ADD COLUMN task_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN task_plate INTEGER NOT NULL DEFAULT 0;`,
	// The picture a person chose for a project (a path inside its folder).
	`ALTER TABLE projects ADD COLUMN cover TEXT NOT NULL DEFAULT '';`,
	// When a person last marked the failed prints of a task as seen.
	`ALTER TABLE tasks ADD COLUMN issues_seen_at TEXT NOT NULL DEFAULT '';`,
	// Usage of every print: the slicer's estimate and what the printer reported
	// (time, filament per filament of the file and the slot it came from).
	`ALTER TABLE print_jobs ADD COLUMN model TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN est_time_s INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN printer_time_s INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN printer_used_m REAL NOT NULL DEFAULT -1;
	ALTER TABLE print_jobs ADD COLUMN end_progress INTEGER NOT NULL DEFAULT -1;
	CREATE TABLE job_filaments (
		job_id      INTEGER NOT NULL REFERENCES print_jobs(id) ON DELETE CASCADE,
		filament    INTEGER NOT NULL,
		type        TEXT NOT NULL DEFAULT '',
		color       TEXT NOT NULL DEFAULT '',
		est_g       REAL NOT NULL DEFAULT 0,
		est_m       REAL NOT NULL DEFAULT 0,
		unit        INTEGER NOT NULL DEFAULT -2,
		slot        INTEGER NOT NULL DEFAULT 0,
		ext_id      INTEGER NOT NULL DEFAULT 0,
		extruder    INTEGER NOT NULL DEFAULT -1,
		spool       TEXT NOT NULL DEFAULT '',
		used_g      REAL NOT NULL DEFAULT -1,
		used_m      REAL NOT NULL DEFAULT -1,
		used_source TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (job_id, filament)
	);`,
	// How often the print switches filament, as sliced.
	`ALTER TABLE print_jobs ADD COLUMN est_changes INTEGER NOT NULL DEFAULT 0;`,
	// Who started a print: the farm, or someone directly at the printer or from a slicer.
	`ALTER TABLE print_jobs ADD COLUMN source TEXT NOT NULL DEFAULT '';
	UPDATE print_jobs SET source = CASE WHEN project_id > 0 OR task_id > 0 THEN 'farm' ELSE 'direct' END;`,
	// Prints whose start or end happened while the server did not see the printer.
	`ALTER TABLE print_jobs ADD COLUMN start_unseen INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN end_unseen INTEGER NOT NULL DEFAULT 0;`,
	// The build plate on each printer (package plates).
	`CREATE TABLE printer_plate (
		printer_id TEXT PRIMARY KEY,
		plate      TEXT NOT NULL DEFAULT '',
		source     TEXT NOT NULL DEFAULT '',
		code       TEXT NOT NULL DEFAULT '',
		at         TEXT NOT NULL DEFAULT ''
	);`,
	// The plate of the slicer project a print was (number and the name given
	// to it in the slicer), for reports.
	`ALTER TABLE print_jobs ADD COLUMN plate INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN plate_name TEXT NOT NULL DEFAULT '';`,
	// The filament really loaded in the slot each filament of the file was
	// printed with (the colour may differ from the file's).
	`ALTER TABLE job_filaments ADD COLUMN loaded_type TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN loaded_color TEXT NOT NULL DEFAULT '';`,
	// Everything known about how a print was made, for reports and the wear
	// of nozzles and plates: presets, build plate, layer height; per filament
	// the spool really loaded (sub brand, profile, product), the nozzle it went
	// through and what the spool held at the start and the end.
	`ALTER TABLE print_jobs ADD COLUMN slicer TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN machine_preset TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN process_preset TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN layer_height REAL NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN build_plate TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN slice_bed TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN loaded_brand TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN loaded_profile TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN loaded_product TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN preset TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN nozzle_diameter REAL NOT NULL DEFAULT 0;
	ALTER TABLE job_filaments ADD COLUMN nozzle_type TEXT NOT NULL DEFAULT '';
	ALTER TABLE job_filaments ADD COLUMN remain_start_g INTEGER NOT NULL DEFAULT -1;
	ALTER TABLE job_filaments ADD COLUMN remain_start_pct INTEGER NOT NULL DEFAULT -1;
	ALTER TABLE job_filaments ADD COLUMN remain_end_g INTEGER NOT NULL DEFAULT -1;
	ALTER TABLE job_filaments ADD COLUMN remain_end_pct INTEGER NOT NULL DEFAULT -1;`,
	// A deleted project that was printed leaves a record: its print jobs keep
	// project_id, and this says what it was and how it went (by hand, or the
	// automatic cleanup of printed one-off products).
	`CREATE TABLE deleted_projects (
		project_id INTEGER PRIMARY KEY,
		code       TEXT NOT NULL,
		name       TEXT NOT NULL,
		kind       TEXT NOT NULL,
		category   TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		deleted_at TEXT NOT NULL,
		how        TEXT NOT NULL,
		jobs       INTEGER NOT NULL DEFAULT 0,
		tasks      INTEGER NOT NULL DEFAULT 0
	);`,
	// A print the printer finished but a person found bad: the job keeps the
	// printer's result (finished) and says it was rejected, when and why; its
	// queue plate counts as not printed.
	`ALTER TABLE print_jobs ADD COLUMN rejected_at TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN reject_reason TEXT NOT NULL DEFAULT '';`,
	// The nozzles a person put on each printer extruder; their work is counted
	// from the prints made while they were on (see NozzleWork).
	`CREATE TABLE nozzles (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id   TEXT NOT NULL,
		extruder     INTEGER NOT NULL DEFAULT 0,
		diameter     REAL NOT NULL DEFAULT 0,
		type         TEXT NOT NULL DEFAULT '',
		note         TEXT NOT NULL DEFAULT '',
		limit_h      REAL NOT NULL DEFAULT 0,
		limit_kg     REAL NOT NULL DEFAULT 0,
		installed_at TEXT NOT NULL,
		removed_at   TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_nozzles_printer ON nozzles(printer_id);`,
	// The colours fixed for the filaments of a task under the colour rule
	// "same" (JSON: filament number -> type and colour).
	`ALTER TABLE tasks ADD COLUMN color_set TEXT NOT NULL DEFAULT '';`,
	// Changes a person made by hand to the counts of a task plate (needed and
	// done): prints counted by the farm are in print_jobs, these are not.
	`CREATE TABLE task_plate_edits (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id     INTEGER NOT NULL,
		plate       INTEGER NOT NULL,
		at          TEXT NOT NULL,
		copies_from INTEGER NOT NULL,
		copies_to   INTEGER NOT NULL,
		done_from   INTEGER NOT NULL,
		done_to     INTEGER NOT NULL,
		reason      TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_task_plate_edits_task ON task_plate_edits(task_id);`,
	// Purchases of filament, nozzles, build plates and other consumables: an
	// order (one price for a bundle) and what was in it; and counts of the
	// filament on the shelf a person made, by material and colour.
	`CREATE TABLE purchases (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		bought_on  TEXT NOT NULL,
		shop       TEXT NOT NULL DEFAULT '',
		url        TEXT NOT NULL DEFAULT '',
		bundle     INTEGER NOT NULL DEFAULT 0,
		price      REAL NOT NULL DEFAULT 0,
		currency   TEXT NOT NULL DEFAULT '',
		note       TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);
	CREATE TABLE purchase_items (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		purchase_id   INTEGER NOT NULL REFERENCES purchases(id) ON DELETE CASCADE,
		kind          TEXT NOT NULL,
		brand         TEXT NOT NULL DEFAULT '',
		product       TEXT NOT NULL DEFAULT '',
		material      TEXT NOT NULL DEFAULT '',
		color         TEXT NOT NULL DEFAULT '',
		color_name    TEXT NOT NULL DEFAULT '',
		qty           INTEGER NOT NULL DEFAULT 1,
		unit_g        REAL NOT NULL DEFAULT 0,
		size          TEXT NOT NULL DEFAULT '',
		printer_model TEXT NOT NULL DEFAULT '',
		price         REAL NOT NULL DEFAULT 0,
		note          TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_purchase_items_purchase ON purchase_items(purchase_id);
	CREATE TABLE filament_counts (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		at         TEXT NOT NULL,
		material   TEXT NOT NULL,
		color      TEXT NOT NULL,
		color_name TEXT NOT NULL DEFAULT '',
		grams      REAL NOT NULL,
		note       TEXT NOT NULL DEFAULT ''
	);`,
	// Questions to the operator about a spool: which filament went into a slot
	// after a runout or a spool change the AMS could not read, and the answer.
	`CREATE TABLE spool_asks (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id  TEXT NOT NULL,
		unit        INTEGER NOT NULL,
		slot        INTEGER NOT NULL,
		ext_id      INTEGER NOT NULL DEFAULT 0,
		slot_name   TEXT NOT NULL DEFAULT '',
		job_id      INTEGER NOT NULL DEFAULT 0,
		reason      TEXT NOT NULL,
		created_at  TEXT NOT NULL,
		prev_type   TEXT NOT NULL DEFAULT '',
		prev_brand  TEXT NOT NULL DEFAULT '',
		prev_color  TEXT NOT NULL DEFAULT '',
		prev_profile TEXT NOT NULL DEFAULT '',
		answer      TEXT NOT NULL DEFAULT '',
		answered_at TEXT NOT NULL DEFAULT '',
		type        TEXT NOT NULL DEFAULT '',
		brand       TEXT NOT NULL DEFAULT '',
		color       TEXT NOT NULL DEFAULT '',
		profile_id  TEXT NOT NULL DEFAULT '',
		closed_at   TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_spool_asks_printer ON spool_asks(printer_id, closed_at);`,
	// When the farm server itself ran: outside these spans nothing is known
	// about the printers (reports show it as unknown, not as "off").
	`CREATE TABLE server_runs (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		started_at TEXT NOT NULL,
		seen_at    TEXT NOT NULL
	);`,
	// A print file the cleanup could not delete because the printer was already
	// printing the next job: deleted once the printer stops printing.
	`ALTER TABLE print_jobs ADD COLUMN file_left TEXT NOT NULL DEFAULT '';
	UPDATE print_jobs SET file_left = file
		WHERE cleanup LIKE '%print file not deleted: print files cannot be deleted while the printer is printing%'
		AND file <> '' AND file NOT LIKE '/data/%' AND ended_at >= '2026-12-01';`,
	// Bambu jobs keep the path inside the 3MF (/data/Metadata/...): their left
	// file is found by the job name.
	`UPDATE print_jobs SET file_left = file
		WHERE cleanup LIKE '%print file not deleted: print files cannot be deleted while the printer is printing%'
		AND file_left = '' AND file <> '' AND ended_at >= '2026-12-01';`,
	// The project file a job printed (path inside the project folder, e.g.
	// slicer/<variant>/x.3mf), kept for the reports after the project is deleted.
	`ALTER TABLE print_jobs ADD COLUMN project_path TEXT NOT NULL DEFAULT '';
	UPDATE print_jobs SET project_path = COALESCE((SELECT path FROM project_files f WHERE f.id = print_jobs.project_file_id), '')
		WHERE project_file_id > 0;`,
	// Power meter readings: a printer's draw while idle (watts), or the energy
	// a meter counted over one print (kWh, with the job).
	`CREATE TABLE power_readings (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		kind       TEXT NOT NULL,
		watts      REAL NOT NULL DEFAULT 0,
		kwh        REAL NOT NULL DEFAULT 0,
		job_id     INTEGER NOT NULL DEFAULT 0,
		note       TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);`,
	// Build plates one by one (each physical plate, with its two sides), to
	// count what each one printed until it is thrown away. mark is the code a
	// plate may carry so a camera can tell it (none yet). The plate on each
	// printer and the plate of each print name the plate and its side.
	`CREATE TABLE plate_units (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		type          TEXT NOT NULL,
		name          TEXT NOT NULL,
		mark          TEXT NOT NULL DEFAULT '',
		sides         INTEGER NOT NULL DEFAULT 2,
		home_printer  TEXT NOT NULL DEFAULT '',
		last_side     INTEGER NOT NULL DEFAULT 0,
		added_at      TEXT NOT NULL,
		retired_at    TEXT NOT NULL DEFAULT '',
		retire_reason TEXT NOT NULL DEFAULT '',
		note          TEXT NOT NULL DEFAULT ''
	);
	ALTER TABLE printer_plate ADD COLUMN unit INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE printer_plate ADD COLUMN side INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE printer_plate ADD COLUMN unit_how TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN plate_unit INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN plate_side INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE print_jobs ADD COLUMN end_estimated INTEGER NOT NULL DEFAULT 0;`,
	// A one-off order made for a product of the catalog (its parent), kept
	// after the order is deleted, for the product's summary.
	`ALTER TABLE projects ADD COLUMN parent_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE deleted_projects ADD COLUMN parent_id INTEGER NOT NULL DEFAULT 0;`,
	// A task whose long plates the queue keeps for the night window.
	`ALTER TABLE tasks ADD COLUMN night INTEGER NOT NULL DEFAULT 0;`,
	// The purchase line a plate or a nozzle came from (0 = not said).
	`ALTER TABLE plate_units ADD COLUMN purchase_item_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE nozzles ADD COLUMN purchase_item_id INTEGER NOT NULL DEFAULT 0;`,
	// The shop's order number of a one-off order.
	`ALTER TABLE projects ADD COLUMN order_ref TEXT NOT NULL DEFAULT '';
	ALTER TABLE deleted_projects ADD COLUMN order_ref TEXT NOT NULL DEFAULT '';`,
	// A rejected print taken back from its task plate (to print it again);
	// 0 for one only marked bad. Old rejects were all taken back.
	`ALTER TABLE print_jobs ADD COLUMN reject_reprint INTEGER NOT NULL DEFAULT 0;
	UPDATE print_jobs SET reject_reprint = 1 WHERE rejected_at != '' AND task_id > 0;`,
	// Consumables of the printers: PTFE tubes of AMS slots and the parts the
	// owner names (see Consumable).
	`CREATE TABLE consumables (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		name TEXT NOT NULL,
		on_slot INTEGER NOT NULL DEFAULT 0,
		unit INTEGER NOT NULL DEFAULT 0,
		slot INTEGER NOT NULL DEFAULT 0,
		note TEXT NOT NULL DEFAULT '',
		limit_h REAL NOT NULL DEFAULT 0,
		limit_kg REAL NOT NULL DEFAULT 0,
		installed_at TEXT NOT NULL,
		removed_at TEXT NOT NULL DEFAULT '',
		purchase_item_id INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX idx_consumables_printer ON consumables(printer_id);`,
	// Service of the printers (see ServiceJob): the jobs the owner names, when
	// each was done, and the services planned for the operator (ServiceOrder).
	`CREATE TABLE service_jobs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		name TEXT NOT NULL,
		note TEXT NOT NULL DEFAULT '',
		every_h REAL NOT NULL DEFAULT 0,
		every_kg REAL NOT NULL DEFAULT 0,
		every_days REAL NOT NULL DEFAULT 0,
		since TEXT NOT NULL,
		created_at TEXT NOT NULL
	);
	CREATE INDEX idx_service_jobs_printer ON service_jobs(printer_id);
	CREATE TABLE service_orders (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		printer_id TEXT NOT NULL,
		day TEXT NOT NULL,
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		finished_at TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_service_orders_printer ON service_orders(printer_id);
	CREATE TABLE service_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		order_id INTEGER NOT NULL REFERENCES service_orders(id) ON DELETE CASCADE,
		kind TEXT NOT NULL,
		ref_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		done_at TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX idx_service_items_order ON service_items(order_id);
	CREATE TABLE service_done (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		job_id INTEGER NOT NULL REFERENCES service_jobs(id) ON DELETE CASCADE,
		done_at TEXT NOT NULL,
		note TEXT NOT NULL DEFAULT '',
		order_id INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX idx_service_done_job ON service_done(job_id);`,
	// Serial tasks (see Task.Pieces): pieces asked for, pieces per print of a
	// plate, and for each print the pieces on its plate and the good ones.
	`ALTER TABLE tasks ADD COLUMN pieces INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE task_plates ADD COLUMN per_plate TEXT NOT NULL DEFAULT '';
	ALTER TABLE print_jobs ADD COLUMN pieces INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE print_jobs ADD COLUMN good INTEGER NOT NULL DEFAULT 0;`,
	// Series (Production page): serial tasks made together under one name.
	// Serial tasks made before get a series of their own.
	`CREATE TABLE series (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		notes TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);
	ALTER TABLE tasks ADD COLUMN series_id INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN only_printers TEXT NOT NULL DEFAULT '';
	INSERT INTO series (id, name, created_at) SELECT id, CASE WHEN name != '' THEN name ELSE
		COALESCE((SELECT p.name FROM projects p WHERE p.id = tasks.project_id), 'Series') END, created_at FROM tasks WHERE pieces > 0;
	UPDATE tasks SET series_id = id WHERE pieces > 0;
	CREATE INDEX idx_tasks_series ON tasks(series_id);`,
	// Serial tasks laid out by the farm (see Task.AutoCopies) and the spare
	// for prints that come out bad (Task.Spare).
	`ALTER TABLE tasks ADD COLUMN auto_copies INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE tasks ADD COLUMN spare INTEGER NOT NULL DEFAULT 0;`,
	// Several kinds of product on one plate (see TaskKind); print_jobs.kinds
	// are the pieces of each on the plate of a print (JobKind, JSON).
	`CREATE TABLE task_kinds (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		kind INTEGER NOT NULL,
		name TEXT NOT NULL,
		project_id INTEGER NOT NULL,
		variant TEXT NOT NULL DEFAULT '',
		pieces INTEGER NOT NULL,
		done INTEGER NOT NULL DEFAULT 0,
		spare INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (task_id, kind)
	);
	ALTER TABLE print_jobs ADD COLUMN kinds TEXT NOT NULL DEFAULT '';`,
	// The due time of serial tasks, and no printing in the quiet hours.
	`ALTER TABLE tasks ADD COLUMN due_at TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN quiet INTEGER NOT NULL DEFAULT 0;`,
	// Filament counted by spool (see spools.go): the spools with a chip, the
	// parts of prints fed from each spool, the spools used up.
	`CREATE TABLE spools (
		uuid TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		name TEXT NOT NULL,
		color TEXT NOT NULL,
		profile_id TEXT NOT NULL,
		product_id TEXT NOT NULL,
		weight_g INTEGER NOT NULL,
		start_g REAL NOT NULL,
		start_src TEXT NOT NULL,
		base_g REAL NOT NULL,
		started_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		printer_id TEXT NOT NULL,
		unit INTEGER NOT NULL,
		slot INTEGER NOT NULL,
		ext_id INTEGER NOT NULL,
		seen_at TEXT NOT NULL,
		printer_g INTEGER NOT NULL,
		printer_at TEXT NOT NULL,
		emptied_at TEXT NOT NULL,
		note TEXT NOT NULL
	);
	CREATE TABLE spool_feeds (
		job_id INTEGER NOT NULL,
		filament INTEGER NOT NULL,
		seq INTEGER NOT NULL,
		unit INTEGER NOT NULL,
		slot INTEGER NOT NULL,
		ext_id INTEGER NOT NULL,
		spool TEXT NOT NULL,
		from_pct REAL NOT NULL,
		at TEXT NOT NULL,
		grams REAL NOT NULL,
		PRIMARY KEY (job_id, filament, seq)
	);
	CREATE INDEX idx_spool_feeds_spool ON spool_feeds(spool);
	INSERT INTO spool_feeds (job_id, filament, seq, unit, slot, ext_id, spool, from_pct, at, grams)
		SELECT f.job_id, f.filament, 0, f.unit, f.slot, f.ext_id, f.spool, 0, j.started_at, f.used_g
		FROM job_filaments f JOIN print_jobs j ON j.id = f.job_id;
	CREATE TABLE spool_runouts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		at TEXT NOT NULL,
		printer_id TEXT NOT NULL,
		unit INTEGER NOT NULL,
		slot INTEGER NOT NULL,
		spool TEXT NOT NULL,
		type TEXT NOT NULL,
		color TEXT NOT NULL,
		job_id INTEGER NOT NULL,
		counted_g REAL NOT NULL,
		start_g REAL NOT NULL,
		start_src TEXT NOT NULL
	);`,
	// Spools a person took out of use, with what was left on them (-1 = not
	// said); a new spool counts from the weight in its chip.
	`ALTER TABLE spool_runouts ADD COLUMN by_person INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE spool_runouts ADD COLUMN over_g REAL NOT NULL DEFAULT -1;
	UPDATE spools SET start_src = 'full' WHERE start_src = 'guess';`,
	// What really fed a part of a print when the printer was told something
	// else (leftovers mode): '' = as the printer said; color '-' = nobody
	// cares, not taken off the stock.
	`ALTER TABLE spool_feeds ADD COLUMN type TEXT NOT NULL DEFAULT '';
	ALTER TABLE spool_feeds ADD COLUMN color TEXT NOT NULL DEFAULT '';`,
	// Filament taken off the stock by a person: spools without a chip, known
	// only by material and colour.
	`CREATE TABLE filament_writeoffs (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		at         TEXT NOT NULL,
		material   TEXT NOT NULL,
		color      TEXT NOT NULL,
		color_name TEXT NOT NULL DEFAULT '',
		grams      REAL NOT NULL,
		reason     TEXT NOT NULL,
		note       TEXT NOT NULL DEFAULT ''
	);`,
	`ALTER TABLE print_jobs ADD COLUMN start_estimated INTEGER NOT NULL DEFAULT 0;`,
	// Things of a print found bad, and the task plates that print only them.
	`CREATE TABLE bad_parts (
		id     INTEGER PRIMARY KEY AUTOINCREMENT,
		job_id INTEGER NOT NULL REFERENCES print_jobs(id) ON DELETE CASCADE,
		at     TEXT NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		parts  TEXT NOT NULL,
		share  REAL NOT NULL DEFAULT 0,
		plate  INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX idx_bad_parts_job ON bad_parts(job_id);
	ALTER TABLE task_plates ADD COLUMN of_plate INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE task_plates ADD COLUMN parts TEXT NOT NULL DEFAULT '';
	ALTER TABLE task_plates ADD COLUMN share REAL NOT NULL DEFAULT 1;`,
	// When another slicer project took the place of the variant's ('' = never):
	// the plates of prints from before are not the plates of the file now.
	`ALTER TABLE project_files ADD COLUMN replaced_at TEXT NOT NULL DEFAULT '';`,
}

// PrinterSettings are farm settings of one printer kept in the database.
type PrinterSettings struct {
	Recording   string // persistent recording policy: off or always
	TransferBps int64  // measured download speed, 0 = unknown
}

// AllPrinterSettings returns the settings of every known printer.
func (s *Store) AllPrinterSettings(ctx context.Context) (map[string]PrinterSettings, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, recording, transfer_bps FROM printers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PrinterSettings{}
	for rows.Next() {
		var id string
		var ps PrinterSettings
		if err := rows.Scan(&id, &ps.Recording, &ps.TransferBps); err != nil {
			return nil, err
		}
		out[id] = ps
	}
	return out, rows.Err()
}

// SetRecordingPolicy stores the persistent recording policy (off or always).
func (s *Store) SetRecordingPolicy(ctx context.Context, id, mode string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE printers SET recording = ? WHERE id = ?`, mode, id)
	return err
}

// SetTransferRate stores the measured download speed of a printer.
func (s *Store) SetTransferRate(ctx context.Context, id string, bps int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE printers SET transfer_bps = ? WHERE id = ?`, bps, id)
	return err
}

// HMSRule overrides the importance of an error code for the whole farm.
type HMSRule struct {
	Code      string    `json:"code"`
	Level     string    `json:"level"`
	Note      string    `json:"note"`
	UpdatedAt time.Time `json:"updated_at"`
}

// HMSRules returns all rules.
func (s *Store) HMSRules(ctx context.Context) ([]HMSRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT code, level, note, updated_at FROM hms_rules ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HMSRule{}
	for rows.Next() {
		var r HMSRule
		var ts string
		if err := rows.Scan(&r.Code, &r.Level, &r.Note, &ts); err != nil {
			return nil, err
		}
		r.UpdatedAt, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetHMSRule creates or replaces a rule.
func (s *Store) SetHMSRule(ctx context.Context, r HMSRule) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO hms_rules (code, level, note, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(code) DO UPDATE SET level = excluded.level, note = excluded.note, updated_at = excluded.updated_at`,
		r.Code, r.Level, r.Note, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// DeleteHMSRule removes a rule; the code falls back to its default level.
func (s *Store) DeleteHMSRule(ctx context.Context, code string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM hms_rules WHERE code = ?`, code)
	return err
}

// Connectivity is the last online/offline event of a printer.
type Connectivity struct {
	Online bool
	At     time.Time
}

// LastConnectivity returns, per printer, its last online/offline event.
func (s *Store) LastConnectivity(ctx context.Context) (map[string]Connectivity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, kind, ts FROM printer_events
		WHERE id IN (SELECT MAX(id) FROM printer_events WHERE kind IN ('online', 'offline') GROUP BY printer_id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Connectivity{}
	for rows.Next() {
		var id, kind, at string
		if err := rows.Scan(&id, &kind, &at); err != nil {
			return nil, err
		}
		out[id] = Connectivity{Online: kind == "online", At: parseTS(at)}
	}
	return out, rows.Err()
}

// ActiveHMS returns, per printer, the error codes that were raised and not cleared
// according to the stored events. Used to avoid repeating events after a restart.
func (s *Store) ActiveHMS(ctx context.Context) (map[string]map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, kind, json_extract(data, '$.code')
		FROM printer_events WHERE kind IN ('hms_error', 'hms_cleared') ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var pid, kind string
		var code sql.NullString
		if err := rows.Scan(&pid, &kind, &code); err != nil {
			return nil, err
		}
		if !code.Valid {
			continue
		}
		if out[pid] == nil {
			out[pid] = map[string]bool{}
		}
		if kind == "hms_error" {
			out[pid][code.String] = true
		} else {
			delete(out[pid], code.String)
		}
	}
	return out, rows.Err()
}

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: single writer keeps things simple and safe
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// BackupTo writes a consistent, compacted copy of the database to path, which
// must not exist yet. The live database stays usable while it runs.
func (s *Store) BackupTo(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ResolvePrinter fills in the internal id and the label of a configured printer and
// stores it. A printer without an id is matched to a known one by its configured
// host; otherwise it gets a new id. A printer without a label keeps its stored
// label or gets the next free number.
func (s *Store) ResolvePrinter(ctx context.Context, p *printer.Config) error {
	var storedLabel string
	if p.ID == "" && p.Host != "" {
		err := s.db.QueryRowContext(ctx, `SELECT id, label FROM printers WHERE host = ?`, p.Host).Scan(&p.ID, &storedLabel)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	} else if p.ID != "" {
		err := s.db.QueryRowContext(ctx, `SELECT label FROM printers WHERE id = ?`, p.ID).Scan(&storedLabel)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if p.ID == "" {
		p.ID = "prn-" + randomHex(4)
	}
	if p.Label == "" {
		p.Label = storedLabel
	}
	if p.Name == "" && p.ID != "" {
		_ = s.db.QueryRowContext(ctx, `SELECT name FROM printers WHERE id = ?`, p.ID).Scan(&p.Name)
	}
	if p.Label == "" {
		n, err := s.nextNumericLabel(ctx)
		if err != nil {
			return err
		}
		p.Label = strconv.Itoa(n)
	}
	var other string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM printers WHERE label = ? AND id <> ?`, p.Label, p.ID).Scan(&other)
	if err == nil {
		return fmt.Errorf("label %q is already used by printer %s", p.Label, other)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return s.UpsertPrinter(ctx, *p)
}

func (s *Store) nextNumericLabel(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT label FROM printers`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	maxN := 0
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return 0, err
		}
		if n, err := strconv.Atoi(l); err == nil && n > maxN {
			maxN = n
		}
	}
	return maxN + 1, rows.Err()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ErrLabelTaken is returned when a label is already used by another printer.
var ErrLabelTaken = errors.New("label is already used by another printer")

// SetPrinterMeta changes the label and display name of a printer.
func (s *Store) SetPrinterMeta(ctx context.Context, id, label, name string) error {
	var other string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM printers WHERE label = ? AND id <> ?`, label, id).Scan(&other)
	if err == nil {
		return ErrLabelTaken
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE printers SET label = ?, name = ?, updated_at = ? WHERE id = ?`,
		label, name, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// PrinterMeta returns the stored label and name of a printer.
func (s *Store) PrinterMeta(ctx context.Context, id string) (label, name string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT label, name FROM printers WHERE id = ?`, id).Scan(&label, &name)
	return
}

// ListPrinters returns every printer of the farm, oldest first.
func (s *Store) ListPrinters(ctx context.Context) ([]printer.Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, label, name, brand, model, host, serial, access_code
		FROM printers ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []printer.Config
	for rows.Next() {
		var p printer.Config
		if err := rows.Scan(&p.ID, &p.Label, &p.Name, &p.Brand, &p.Model, &p.Host, &p.Serial, &p.AccessCode); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddPrinter stores a new printer: it gets a new internal id and, without a
// label, the next free number.
func (s *Store) AddPrinter(ctx context.Context, p *printer.Config) error {
	p.ID = "prn-" + randomHex(4)
	if p.Label == "" {
		n, err := s.nextNumericLabel(ctx)
		if err != nil {
			return err
		}
		p.Label = strconv.Itoa(n)
	}
	var other string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM printers WHERE label = ?`, p.Label).Scan(&other)
	if err == nil {
		return ErrLabelTaken
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return s.UpsertPrinter(ctx, *p)
}

// DeletePrinter removes a printer with its identity and event log. Print jobs
// and collected media stay as history.
func (s *Store) DeletePrinter(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM printers WHERE id = ?`,
		`DELETE FROM printer_identity WHERE printer_id = ?`,
		`DELETE FROM printer_events WHERE printer_id = ?`,
		`DELETE FROM printer_group_members WHERE printer_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Setting returns a stored server setting, "" when not set.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSetting stores a server setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// UpsertPrinter records a printer. An empty access code keeps the stored one.
func (s *Store) UpsertPrinter(ctx context.Context, p printer.Config) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO printers (id, label, name, brand, model, host, serial, access_code, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET label=excluded.label, name=excluded.name, brand=excluded.brand,
			model=excluded.model, host=excluded.host, serial=excluded.serial,
			access_code=CASE WHEN excluded.access_code <> '' THEN excluded.access_code ELSE access_code END,
			updated_at=excluded.updated_at`,
		p.ID, p.Label, p.Name, p.Brand, p.Model, p.Host, p.Serial, p.AccessCode, now, now)
	return err
}

// InsertEvent stores an event and returns its id.
func (s *Store) InsertEvent(ctx context.Context, e printer.Event) (int64, error) {
	var data []byte
	if len(e.Data) > 0 {
		var err error
		if data, err = json.Marshal(e.Data); err != nil {
			return 0, err
		}
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO printer_events (printer_id, ts, kind, message, data) VALUES (?, ?, ?, ?, ?)`,
		e.PrinterID, e.Time.UTC().Format(time.RFC3339Nano), e.Kind, e.Message, nullable(data))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListEvents returns the newest events first; printerID may be empty for all printers.
func (s *Store) ListEvents(ctx context.Context, printerID string, limit int) ([]printer.Event, error) {
	return s.listEvents(ctx, printerID, "", limit, 0)
}

// notIgnored leaves out the errors whose code the farm ignores.
const notIgnored = ` AND NOT (kind IN ('hms_error', 'hms_cleared', 'print_error')
	AND COALESCE(json_extract(data, '$.code'), '') IN (SELECT code FROM hms_rules WHERE level = 'ignore'))`

// EventsPage returns a page of the events of a printer, newest first, without
// the errors the farm ignores, and how many there are in all.
func (s *Store) EventsPage(ctx context.Context, printerID string, limit, offset int) ([]printer.Event, int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM printer_events WHERE (? = '' OR printer_id = ?)`+notIgnored,
		printerID, printerID).Scan(&n)
	if err != nil {
		return nil, 0, err
	}
	l, err := s.listEvents(ctx, printerID, notIgnored, limit, max(offset, 0))
	return l, n, err
}

func (s *Store) listEvents(ctx context.Context, printerID, where string, limit, offset int) ([]printer.Event, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT id, printer_id, ts, kind, message, data FROM printer_events WHERE 1`
	args := []any{}
	if printerID != "" {
		q += ` AND printer_id = ?`
		args = append(args, printerID)
	}
	q += where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []printer.Event{}
	for rows.Next() {
		var e printer.Event
		var ts string
		var data sql.NullString
		if err := rows.Scan(&e.ID, &e.PrinterID, &ts, &e.Kind, &e.Message, &data); err != nil {
			return nil, err
		}
		e.Time, _ = time.Parse(time.RFC3339Nano, ts)
		if data.Valid && data.String != "" {
			_ = json.Unmarshal([]byte(data.String), &e.Data)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LoadIdentity implements printer.IdentityStore.
func (s *Store) LoadIdentity(ctx context.Context, printerID string) (printer.Identity, bool, error) {
	var id printer.Identity
	var ts string
	err := s.db.QueryRowContext(ctx, `SELECT serial, ip, mac, config_host, model, firmware, updated_at
		FROM printer_identity WHERE printer_id = ?`, printerID).
		Scan(&id.Serial, &id.IP, &id.MAC, &id.ConfigHost, &id.Model, &id.Firmware, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return id, false, nil
	}
	if err != nil {
		return id, false, err
	}
	id.UpdatedAt, _ = time.Parse(time.RFC3339Nano, ts)
	return id, true, nil
}

// SaveIdentity implements printer.IdentityStore. Empty fields keep their stored value.
func (s *Store) SaveIdentity(ctx context.Context, printerID string, id printer.Identity) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO printer_identity (printer_id, serial, ip, mac, config_host, model, firmware, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(printer_id) DO UPDATE SET
			serial      = CASE WHEN excluded.serial   <> '' THEN excluded.serial   ELSE serial   END,
			ip          = CASE WHEN excluded.ip       <> '' THEN excluded.ip       ELSE ip       END,
			mac         = CASE WHEN excluded.mac      <> '' THEN excluded.mac      ELSE mac      END,
			config_host = excluded.config_host,
			model       = CASE WHEN excluded.model    <> '' THEN excluded.model    ELSE model    END,
			firmware    = CASE WHEN excluded.firmware <> '' THEN excluded.firmware ELSE firmware END,
			updated_at  = excluded.updated_at`,
		printerID, id.Serial, id.IP, id.MAC, id.ConfigHost, id.Model, id.Firmware,
		id.UpdatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil || id.IP == "" {
		return err
	}
	// The printer's record follows the address it was last reached at, so
	// the next start goes there first (a printer that moved is found again
	// either way, see the drivers' relocation).
	_, err = s.db.ExecContext(ctx, `UPDATE printers SET host = ? WHERE id = ? AND host != ?`, id.IP, printerID, id.IP)
	return err
}

func nullable(b []byte) any {
	if b == nil {
		return nil
	}
	return string(b)
}
