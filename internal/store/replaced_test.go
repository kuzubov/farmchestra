package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A print from before its slicer project was replaced under the same name.
func TestJobPlateReplaced(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	at := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	if _, err := st.db.Exec(`INSERT INTO projects (id, name, folder, created_at, updated_at) VALUES (1, 'Cutter', 'cutter_P0001', ?, ?)`, ts(at), ts(at)); err != nil {
		t.Fatal(err)
	}
	f := &ProjectFile{ProjectID: 1, Path: "slicer/upper/u.3mf", Kind: "slicer", ModTime: at}
	if err := st.SaveProjectFile(ctx, f); err != nil {
		t.Fatal(err)
	}
	for id, start := range map[int]time.Time{1: at, 2: at.Add(2 * time.Hour)} {
		if _, err := st.db.Exec(`INSERT INTO print_jobs (id, printer_id, name, file, started_at, result, project_id, project_file_id, project_path, plate)
			VALUES (?, 'p', 'u', 'u', ?, 'finished', 1, ?, ?, 3)`, id, ts(start), f.ID, f.Path); err != nil {
			t.Fatal(err)
		}
	}
	if j, err := st.JobPlate(ctx, 1); err != nil || j.Replaced || j.Path != f.Path {
		t.Fatalf("never replaced: %+v, %v", j, err)
	}
	if err := st.SetFileReplaced(ctx, f.ID, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Reading the file again (a repair, a sync) keeps the mark.
	if err := st.SaveProjectFile(ctx, f); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]bool{1: true, 2: false} {
		if j, err := st.JobPlate(ctx, id); err != nil || j.Replaced != want {
			t.Errorf("print %d: replaced %v, want %v (%v)", id, j.Replaced, want, err)
		}
	}
}
