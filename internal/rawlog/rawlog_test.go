package rawlog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteAndPrune(t *testing.T) {
	dir := t.TempDir()
	w, err := Open(dir, "p1")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(`{"a":1}`))
	w.Write([]byte(`{"a":2}`))
	w.Close()
	today := filepath.Join(dir, "p1_"+time.Now().Format("2006-01-02")+".jsonl")
	if b, err := os.ReadFile(today); err != nil || string(b) != "{\"a\":1}\n{\"a\":2}\n" {
		t.Fatalf("today's file: %q %v", b, err)
	}
	old := filepath.Join(dir, "p1.jsonl") // a single file of an older version
	if err := os.WriteFile(old, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-Keep - time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if n := Prune(dir, Keep); n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	if _, err := os.Stat(today); err != nil {
		t.Fatal("today's file deleted")
	}
	var nilW *Writer
	nilW.Write([]byte("x")) // no raw log: does nothing
}
