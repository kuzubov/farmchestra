package moonraker

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// replay plays the recorded runout of a K2 Plus (2026-12-24): the spool in 1B
// ends at 17:26, the printer stops at 17:38, a spool goes in at 17:40, a person
// presses Resume at 17:44, it prints at 17:46. start is the flag before it.
type replay struct {
	t     *testing.T
	w     watch
	doc   map[string]any
	lines []replayLine
	now   time.Time
}

type replayLine struct {
	T      string         `json:"t"`
	Status map[string]any `json:"status"`
	Gcode  string         `json:"gcode"`
}

func newReplay(t *testing.T) *replay {
	t.Helper()
	f, err := os.Open("testdata/k2plus_runout.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := &replay{t: t, w: newWatch(), doc: load(t)}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l replayLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		r.lines = append(r.lines, l)
	}
	r.set(`{"print_stats":{"state":"printing"},"idle_timeout":{"state":"Printing"},"box":{"filament_useup":0,"auto_refill":1}}`)
	return r
}

func (r *replay) set(js string) {
	var d map[string]any
	if err := json.Unmarshal([]byte(js), &d); err != nil {
		r.t.Fatal(err)
	}
	merge(r.doc, d)
	r.w.observe(r.doc, r.now)
}

// to plays the record up to a time and gives the status then.
func (r *replay) to(at string) printer.Status {
	for len(r.lines) > 0 && r.lines[0].T <= at {
		l := r.lines[0]
		r.lines = r.lines[1:]
		r.now, _ = time.Parse("15:04:05", l.T)
		if l.Gcode != "" {
			r.w.message(l.Gcode, r.doc, r.now)
			continue
		}
		merge(r.doc, l.Status)
		r.w.observe(r.doc, r.now)
	}
	return r.status()
}

func (r *replay) status() printer.Status {
	st := printer.NewStatus(printer.Config{ID: "k2"})
	applyStatus(r.doc, &st)
	r.w.apply(&st, r.now)
	return st
}

func TestRunoutRecorded(t *testing.T) {
	r := newReplay(t)
	if st := r.to("17:26:01"); st.Runout != nil || len(st.Errors) != 0 {
		t.Fatalf("before: %+v %+v", st.Runout, st.Errors)
	}
	st := r.to("17:30:00") // the tail still prints
	if st.State != printer.StatePrinting || st.Runout == nil || st.Runout.Stopped || st.Runout.Backup ||
		st.Runout.Unit != 0 || st.Runout.Slot != 1 || st.Runout.Color != "000000" {
		t.Fatalf("tail: %s %+v", st.State, st.Runout)
	}
	if len(st.Errors) != 1 || st.Errors[0].Own != "warning" || !strings.Contains(st.Errors[0].Text, "1B") {
		t.Fatalf("tail errors: %+v", st.Errors)
	}
	if st = r.to("17:38:20"); st.State != printer.StatePaused || st.Runout.Stopped || st.Resuming {
		t.Fatalf("stopping: %+v resuming=%v", st.Runout, st.Resuming)
	}
	if st = r.to("17:39:00"); !st.Runout.Stopped || st.Resuming || len(st.Errors) != 1 || st.Errors[0].Own != "critical" {
		t.Fatalf("stopped: %+v %+v resuming=%v", st.Runout, st.Errors, st.Resuming)
	}
	if st = r.to("17:41:00"); st.Trays[1].Empty || !st.Runout.Stopped || st.Resuming {
		t.Fatalf("spool in: %+v", st)
	}
	// The flag falls while it purges: still the same stop.
	if st = r.to("17:45:30"); st.State != printer.StatePaused || !st.Resuming || st.Stage == "" || st.Runout == nil {
		t.Fatalf("resuming: %s %+v", st.State, st.Runout)
	}
	if st = r.to("17:46:05"); st.State != printer.StatePrinting || st.Runout != nil || st.Resuming || len(st.Errors) != 0 {
		t.Fatalf("goes on: %s %+v %+v", st.State, st.Runout, st.Errors)
	}
}

// The flag left over from the print before says nothing.
func TestRunoutOldFlag(t *testing.T) {
	r := newReplay(t)
	r.w, r.lines = newWatch(), nil
	r.set(`{"box":{"filament_useup":1}}`)
	r.set(`{"print_stats":{"state":"paused"}}`)
	if st := r.status(); st.Runout != nil {
		t.Fatalf("old flag: %+v", st.Runout)
	}
}

// Started after the flag rose: the error with an empty slot is enough. With a
// spool in the slot it is another trouble, and no runout.
func TestRunoutFromErrorOnly(t *testing.T) {
	r := newReplay(t)
	r.to("17:38:20")
	r.w = newWatch()
	r.w.observe(r.doc, r.now)
	if st := r.to("17:39:00"); st.Runout == nil || !st.Runout.Stopped || st.Runout.Slot != 1 {
		t.Fatalf("empty slot: %+v", st.Runout)
	}
	r = newReplay(t)
	r.to("17:26:01")
	r.set(`{"print_stats":{"state":"paused"}}`)
	r.w.message(`!! {"code":"key839", "msg":"filament error", "values": [1, "B"]}`, r.doc, r.now)
	if st := r.status(); st.Runout != nil || len(st.Errors) != 1 || st.Errors[0].Code != "key839" ||
		st.Errors[0].Text != "filament error (slot 1B)" || st.Errors[0].Own != "critical" {
		t.Fatalf("spool in the slot: %+v %+v", st.Runout, st.Errors)
	}
}

// Another slot with the same filament: the printer goes on by itself.
func TestRunoutBackup(t *testing.T) {
	r := newReplay(t)
	r.to("17:26:01")
	r.set(`{"box":{"T1":{"vender":["none","none","none","unknown"],"color_value":["-1","0000000","-1","0000000"]}}}`)
	r.set(`{"box":{"filament_useup":1}}`)
	if st := r.status(); st.Runout == nil || !st.Runout.Backup || st.Errors[0].Own != "info" {
		t.Fatalf("backup: %+v %+v", st.Runout, st.Errors)
	}
	r.set(`{"box":{"filament_useup":0}}`)
	if st := r.status(); st.Runout != nil {
		t.Fatalf("switched: %+v", st.Runout)
	}
}

// Errors do not outlive their print.
func TestFaultsEnd(t *testing.T) {
	r := newReplay(t)
	r.w.message(`!! {"code":"key111", "msg":"bad"}`, r.doc, r.now)
	if r.w.message("!! Must home axis first", r.doc, r.now) || r.w.message("// {\"code\":\"key1\"}", r.doc, r.now) {
		t.Fatal("not an error with a code")
	}
	if st := r.status(); len(st.Errors) != 1 || st.Errors[0].Own != "warning" {
		t.Fatalf("%+v", st.Errors)
	}
	r.set(`{"print_stats":{"state":"cancelled"}}`)
	if st := r.status(); len(st.Errors) != 1 {
		t.Fatal("the end must still know the error")
	}
	r.now = r.now.Add(2 * time.Minute)
	if st := r.status(); len(st.Errors) != 0 {
		t.Fatalf("left over: %+v", st.Errors)
	}
}
