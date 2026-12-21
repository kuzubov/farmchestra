package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// Minute states of a printer in the hours report, in rising priority of paint.
const (
	minUnknown = iota // the farm server was not running
	minOff            // printer off / not reachable
	minIdle           // on, not printing
	minWait           // print ended, the bed is not cleared yet
	minPrint          // printing
	minFuture         // not yet
)

// HourCell is one hour of one printer, in minutes:
// [printing, waiting for the operator, off, unknown, not yet].
// The rest of the hour the printer was on and idle.
type HourCell [5]int

// PrinterHours is one printer's hours, day after day (24 cells a day).
type PrinterHours struct {
	ID    string     `json:"id"`
	Label string     `json:"label"`
	Name  string     `json:"name"`
	Model string     `json:"model"`
	Cells []HourCell `json:"cells"`
}

// HoursReport is the work of the printers hour by hour.
type HoursReport struct {
	From     string         `json:"from"` // first day, YYYY-MM-DD (local)
	Days     int            `json:"days"`
	Printers []PrinterHours `json:"printers"`
}

// MaxHoursDays is the longest period of the hours report.
const MaxHoursDays = 92

// Hours works out, for every printer and every local hour of the days from
// "from" (YYYY-MM-DD; "" = so that the period ends today), how many minutes it
// printed, waited for the operator, was off, or was not seen at all.
func (m *Manager) Hours(ctx context.Context, from string, days int) (*HoursReport, error) {
	if days < 1 || days > MaxHoursDays {
		return nil, fmt.Errorf("%w: days is 1 to %d", ErrInput, MaxHoursDays)
	}
	now := m.now()
	var start time.Time
	if from == "" {
		start = time.Date(now.Year(), now.Month(), now.Day()-days+1, 0, 0, 0, 0, time.Local)
	} else {
		t, err := time.ParseInLocation(time.DateOnly, from, time.Local)
		if err != nil {
			return nil, fmt.Errorf("%w: from is YYYY-MM-DD", ErrInput)
		}
		start = t
	}
	end := time.Date(start.Year(), start.Month(), start.Day()+days, 0, 0, 0, 0, time.Local)

	printers, err := m.store.ListPrinters(ctx)
	if err != nil {
		return nil, err
	}
	runs, err := m.store.ServerRuns(ctx, start, end)
	if err != nil {
		return nil, err
	}
	conn, err := m.store.ConnectivityBefore(ctx, start)
	if err != nil {
		return nil, err
	}
	events, err := m.store.EventsOfKinds(ctx, []string{"online", "offline", "bed_clear"}, start, end)
	if err != nil {
		return nil, err
	}
	jobs, err := m.store.ReportJobs(ctx, start, end)
	if err != nil {
		return nil, err
	}

	rep := &HoursReport{From: start.Format(time.DateOnly), Days: days, Printers: []PrinterHours{}}
	for _, p := range printers {
		var evs []store.EventAt
		for _, e := range events {
			if e.PrinterID == p.ID {
				evs = append(evs, e)
			}
		}
		var pj []store.ReportJob
		for _, j := range jobs {
			if j.PrinterID == p.ID {
				pj = append(pj, j)
			}
		}
		c, known := conn[p.ID]
		tl := paintMinutes(start, end, now, runs, known && c.Online, evs, pj)
		rep.Printers = append(rep.Printers, PrinterHours{
			ID: p.ID, Label: p.Label, Name: p.Name, Model: p.Model,
			Cells: hourCells(tl, start, days),
		})
	}
	return rep, nil
}

// timeline is one state per minute from its start.
type timeline struct {
	start time.Time
	min   []uint8
}

func (t *timeline) index(at time.Time) int {
	i := int(at.Sub(t.start) / time.Minute)
	if i < 0 {
		return 0
	}
	if i > len(t.min) {
		return len(t.min)
	}
	return i
}

// paint sets the minutes of [a, b) that are in one of the "over" states.
func (t *timeline) paint(a, b time.Time, v uint8, over ...uint8) {
	for i := t.index(a); i < t.index(b); i++ {
		for _, o := range over {
			if t.min[i] == o {
				t.min[i] = v
				break
			}
		}
	}
}

// paintMinutes builds one printer's minutes over [start, end):
// unknown outside server runs; inside them off or idle by the online/offline
// events (onAtStart = the state before start); printing while a print job
// ran; waiting from a job's end to the bed clear, the next job, the printer
// going off or the end of that server run; future after now.
func paintMinutes(start, end, now time.Time, runs []store.ServerRun, onAtStart bool, evs []store.EventAt, jobs []store.ReportJob) *timeline {
	tl := &timeline{start: start, min: make([]uint8, int(end.Sub(start)/time.Minute))}

	// Connectivity spans, then cut to the server runs.
	online := onAtStart
	at := start
	setConn := func(to time.Time) {
		v := uint8(minOff)
		if online {
			v = minIdle
		}
		for _, r := range runs {
			a, b := maxTime(at, r.Start), minTime(to, r.Seen.Add(time.Minute))
			if b.After(a) {
				tl.paint(a, b, v, minUnknown)
			}
		}
	}
	for _, e := range evs {
		if e.Kind != "online" && e.Kind != "offline" {
			continue
		}
		setConn(e.At)
		online, at = e.Kind == "online", e.At
	}
	setConn(end)

	for i, j := range jobs {
		if j.End.IsZero() {
			// Not ended yet: printing only while the printer is seen. A
			// printer that went off (or a farm server that stopped) with
			// the job open has not told how it ended: the job closes when
			// the printer reports again, until then those hours stay off.
			tl.paint(j.Start, now, minPrint, minIdle)
			continue
		}
		// A print with a known end ran all along, also while the farm
		// server was off; one found ended later: only while it was seen.
		if j.EndKnown {
			tl.paint(j.Start, j.End, minPrint, minIdle, minOff, minUnknown)
		} else {
			tl.paint(j.Start, j.End, minPrint, minIdle, minOff)
		}
		w, _ := waitEnd(runs, evs, jobs, i)
		tl.paint(j.End, w, minWait, minIdle)
	}
	if now.Before(end) {
		for i := tl.index(now); i < len(tl.min); i++ {
			tl.min[i] = minFuture
		}
	}
	return tl
}

// How a wait for the operator ended.
const (
	WaitCleared  = "cleared" // "bed is clear" pressed
	WaitNextJob  = "next"    // the next print started (cleared at the printer)
	WaitOff      = "off"     // the printer went off
	WaitNoServer = "server"  // the farm server stopped
)

// waitEnd is when the wait for hands after jobs[i] ended (the jobs of one
// printer, oldest first, jobs[i] ended): the first of the bed clear, the
// next print, the printer going off and the end of that server run.
func waitEnd(runs []store.ServerRun, evs []store.EventAt, jobs []store.ReportJob, i int) (time.Time, string) {
	j := jobs[i]
	w, how := j.End, WaitNoServer
	for _, r := range runs {
		if !j.End.Before(r.Start) && j.End.Before(r.Seen.Add(time.Minute)) {
			w = r.Seen.Add(time.Minute)
			break
		}
	}
	if i+1 < len(jobs) && jobs[i+1].Start.Before(w) {
		w, how = jobs[i+1].Start, WaitNextJob
	}
	for _, e := range evs {
		if e.At.After(j.End) && e.At.Before(w) && (e.Kind == "bed_clear" || e.Kind == "offline") {
			w, how = e.At, WaitCleared
			if e.Kind == "offline" {
				how = WaitOff
			}
			break
		}
	}
	if w.Before(j.End) {
		w = j.End
	}
	return w, how
}

// hourCells sums the minutes by local hour, 24 a day (on a daylight saving
// day the hours follow the clock).
func hourCells(tl *timeline, start time.Time, days int) []HourCell {
	out := make([]HourCell, 0, days*24)
	for d := 0; d < days; d++ {
		for h := 0; h < 24; h++ {
			a := time.Date(start.Year(), start.Month(), start.Day()+d, h, 0, 0, 0, time.Local)
			b := time.Date(start.Year(), start.Month(), start.Day()+d, h+1, 0, 0, 0, time.Local)
			var c HourCell
			for i := tl.index(a); i < tl.index(b); i++ {
				switch tl.min[i] {
				case minPrint:
					c[0]++
				case minWait:
					c[1]++
				case minOff:
					c[2]++
				case minUnknown:
					c[3]++
				case minFuture:
					c[4]++
				}
			}
			out = append(out, c)
		}
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
