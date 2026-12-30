package slicer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReport(t *testing.T) {
	dir := t.TempDir()
	js := `{"return_code": -100, "error_string": "Failed slicing the model.", "sliced_plates": [{"id": 1,
		"warning_message": "Object can't be printed for empty layer between 0 and 8.36.\nObject: Chuck\n"}, {"id": 2, "warning_message": ""}]}`
	if err := os.WriteFile(filepath.Join(dir, "result.json"), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	r, ok := readReport(dir)
	if !ok || len(r.messages()) != 2 {
		t.Fatalf("%v %+v", ok, r)
	}
	f := &Failure{Code: r.ReturnCode, Text: r.ErrorString, Reasons: r.messages()}
	if got, want := f.Error(), "slicer: Object can't be printed for empty layer between 0 and 8.36.; Object: Chuck (code -100)"; got != want {
		t.Errorf("got %q", got)
	}
	if got := (&Failure{Code: -50, Text: " Empty plate. "}).Error(); got != "slicer: Empty plate. (code -50)" {
		t.Errorf("got %q", got)
	}
}

func TestConsoleReasons(t *testing.T) {
	log := "warning: a.3mf: value \"enabled\" for x is not valid, using \"ensure_all\" instead\r\n" +
		"Flow::spacing() produced negative spacing. Did you set some extrusion width too small?\r\nSlic3r::CLI::run found error, exit\r\n"
	got := consoleReasons(log)
	if len(got) != 1 || got[0] != "Flow::spacing() produced negative spacing. Did you set some extrusion width too small?" {
		t.Errorf("got %q", got)
	}
}
