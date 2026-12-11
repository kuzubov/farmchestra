package datadir

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMove(t *testing.T) {
	base := t.TempDir()
	from, to := filepath.Join(base, "data"), filepath.Join(base, "FarmData")
	write(t, filepath.Join(from, "farm.db"), "db")
	write(t, filepath.Join(from, "media", "p1", "job", "a.mp4"), "video")
	res := Move(from, to)
	if !res.OK || res.Files != 2 {
		t.Fatalf("move: %+v", res)
	}
	if b, err := os.ReadFile(filepath.Join(to, "media", "p1", "job", "a.mp4")); err != nil || string(b) != "video" {
		t.Fatalf("moved file: %q %v", b, err)
	}
	if _, err := os.Stat(from); !os.IsNotExist(err) {
		t.Fatalf("old folder still there: %v", err)
	}
}

func TestCopyTree(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, "a", "x", "f.txt"), "hello")
	if err := copyTree(filepath.Join(base, "a"), filepath.Join(base, "b")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(base, "b", "x", "f.txt")); string(b) != "hello" {
		t.Fatalf("copy: %q", b)
	}
}

func TestCheckTarget(t *testing.T) {
	base := t.TempDir()
	cur := filepath.Join(base, "data")
	write(t, filepath.Join(cur, "farm.db"), "db")
	write(t, filepath.Join(base, "full", "x"), "x")
	if err := os.MkdirAll(filepath.Join(base, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		target string
		ok     bool
	}{
		{filepath.Join(base, "new"), true},
		{filepath.Join(base, "empty"), true},
		{filepath.Join(base, "full"), false},
		{cur, false},
		{filepath.Join(cur, "sub"), false},
		{base, false},
		{"relative", false},
		{filepath.Join(base, "no", "such", "parent"), false},
	}
	for _, c := range cases {
		_, err := CheckTarget(cur, c.target)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.target, err, c.ok)
		}
	}
}
