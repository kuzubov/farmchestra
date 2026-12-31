package manage

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// Reports on how the farm works: how long printers wait for the operator,
// which prints fail and why, how close the slicer's time and weight are.

// printerInfo names the printers for a report.
func (m *Manager) printerInfo(ctx context.Context) (map[string][3]string, []string, error) {
	list, err := m.store.ListPrinters(ctx)
	if err != nil {
		return nil, nil, err
	}
	info := map[string][3]string{}
	var order []string
	for _, p := range list {
		info[p.ID] = [3]string{p.Label, p.Name, p.Model}
		order = append(order, p.ID)
	}
	return info, order, nil
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// ---------------------------------------------------------------- downtime

// Wait is one wait for the operator: a print ended and its bed was not
// cleared yet.
type Wait struct {
	PrinterID string    `json:"printer_id"`
	Label     string    `json:"label"`
	JobID     int64     `json:"job_id"`
	Job       string    `json:"job"`
	Result    string    `json:"result"`
	From      time.Time `json:"from"`
	Minutes   float64   `json:"minutes"`
	How       string    `json:"how"` // cleared, next, off, server
}

// PrinterDowntime is one printer's waits in the period.
type PrinterDowntime struct {
	ID     string         `json:"id"`
	Label  string         `json:"label"`
	Name   string         `json:"name"`
	Model  string         `json:"model"`
	Waits  int            `json:"waits"`
	WaitH  float64        `json:"wait_h"`
	PrintH float64        `json:"print_h"`
	AvgMin float64        `json:"avg_min"`
	MedMin float64        `json:"median_min"`
	MaxMin float64        `json:"max_min"`
	Share  float64        `json:"share"` // wait / (print + wait), 0..1
	ByHow  map[string]int `json:"by_how"`
}

// DowntimeReport is how long the printers stood finished, waiting for hands.
type DowntimeReport struct {
	From      time.Time         `json:"from"`
	To        time.Time         `json:"to"`
	Total     PrinterDowntime   `json:"total"`
	Printers  []PrinterDowntime `json:"printers"`
	ByHour    [24]float64       `json:"by_hour"`    // wait hours by hour of the day
	ByWeekday [7]float64        `json:"by_weekday"` // wait hours, Monday first
	Longest   []Wait            `json:"longest"`
}

// Downtime adds up the waits for the operator in [from, to): from a print's
// end until the bed clear, the next print, the printer going off or the farm
// server stopping (the same waits as the amber marks of the hours report).
func (m *Manager) Downtime(ctx context.Context, from, to time.Time) (*DowntimeReport, error) {
	if from.IsZero() {
		first, err := m.store.FirstJobStart(ctx)
		if err != nil {
			return nil, err
		}
		from = first
	}
	if now := m.now(); to.After(now) {
		to = now
	}
	info, order, err := m.printerInfo(ctx)
	if err != nil {
		return nil, err
	}
	before := from.AddDate(0, 0, -7) // a wait may start before the period
	jobs, err := m.store.ReportJobs(ctx, before, to)
	if err != nil {
		return nil, err
	}
	events, err := m.store.EventsOfKinds(ctx, []string{"online", "offline", "bed_clear"}, before, to)
	if err != nil {
		return nil, err
	}
	runs, err := m.store.ServerRuns(ctx, before, to)
	if err != nil {
		return nil, err
	}

	r := &DowntimeReport{From: from, To: to, Printers: []PrinterDowntime{}, Longest: []Wait{}}
	var all []Wait
	var allMin []float64
	r.Total.ByHow = map[string]int{}
	for _, id := range order {
		var pj []store.ReportJob
		for _, j := range jobs {
			if j.PrinterID == id {
				pj = append(pj, j)
			}
		}
		var evs []store.EventAt
		for _, e := range events {
			if e.PrinterID == id {
				evs = append(evs, e)
			}
		}
		pd := PrinterDowntime{ID: id, Label: info[id][0], Name: info[id][1], Model: info[id][2], ByHow: map[string]int{}}
		var mins []float64
		for i, j := range pj {
			a, b := maxTime(j.Start, from), minTime(j.End, to)
			if j.End.IsZero() {
				b = to
			}
			if b.After(a) {
				pd.PrintH += b.Sub(a).Hours()
			}
			if j.End.IsZero() {
				continue
			}
			w, how := waitEnd(runs, evs, pj, i)
			a, b = maxTime(j.End, from), minTime(w, to)
			if b.Sub(a) < time.Minute {
				continue
			}
			min := b.Sub(a).Minutes()
			mins = append(mins, min)
			pd.Waits++
			pd.WaitH += min / 60
			pd.ByHow[how]++
			r.Total.ByHow[how]++
			all = append(all, Wait{PrinterID: id, Label: pd.Label, JobID: j.ID, Result: j.Result, From: a, Minutes: math.Round(min), How: how})
			for t := a.In(time.Local); t.Before(b); t = t.Add(time.Minute) {
				r.ByHour[t.Hour()] += 1.0 / 60
				r.ByWeekday[(int(t.Weekday())+6)%7] += 1.0 / 60
			}
		}
		allMin = append(allMin, mins...)
		r.Total.Waits += pd.Waits
		r.Total.WaitH += pd.WaitH
		r.Total.PrintH += pd.PrintH
		finishDowntime(&pd, mins)
		r.Printers = append(r.Printers, pd)
	}
	r.Total.Label = "Farm"
	finishDowntime(&r.Total, allMin)
	for i := range r.ByHour {
		r.ByHour[i] = round1(r.ByHour[i])
	}
	for i := range r.ByWeekday {
		r.ByWeekday[i] = round1(r.ByWeekday[i])
	}
	sort.SliceStable(all, func(a, b int) bool { return all[a].Minutes > all[b].Minutes })
	if len(all) > 15 {
		all = all[:15]
	}
	names, err := m.jobNames(ctx, all)
	if err != nil {
		return nil, err
	}
	for i := range all {
		all[i].Job = names[all[i].JobID]
	}
	r.Longest = append(r.Longest, all...) // never null, also with no waits
	return r, nil
}

func finishDowntime(p *PrinterDowntime, mins []float64) {
	if n := len(mins); n > 0 {
		sort.Float64s(mins)
		p.AvgMin = math.Round(p.WaitH * 60 / float64(n))
		p.MedMin = math.Round(mins[n/2])
		if n%2 == 0 {
			p.MedMin = math.Round((mins[n/2-1] + mins[n/2]) / 2)
		}
		p.MaxMin = math.Round(mins[n-1])
	}
	if t := p.WaitH + p.PrintH; t > 0 {
		p.Share = math.Round(p.WaitH/t*1000) / 1000
	}
	p.WaitH, p.PrintH = round1(p.WaitH), round1(p.PrintH)
}

func (m *Manager) jobNames(ctx context.Context, ws []Wait) (map[int64]string, error) {
	out := map[int64]string{}
	for _, w := range ws {
		if _, ok := out[w.JobID]; ok {
			continue
		}
		j, err := m.store.GetJob(ctx, w.JobID)
		if err != nil {
			out[w.JobID] = ""
			continue
		}
		out[w.JobID] = j.Name
	}
	return out, nil
}

// ---------------------------------------------------------------- failures

// FailSum counts prints and what the bad ones wasted.
type FailSum struct {
	Name     string `json:"name"`
	Prints   int    `json:"prints"` // that started printing
	Good     int    `json:"good"`
	Failed   int    `json:"failed"`
	Canceled int    `json:"canceled"`
	Rejected int    `json:"rejected"` // finished, found bad
	Bad      int    `json:"bad"`
	// Units and BadUnits: the products of a series one by one, any other
	// print is one.
	Units    int     `json:"units"`
	BadUnits int     `json:"bad_units"`
	Rate     float64 `json:"rate"` // bad units / all units, 0..1
	WasteG   float64 `json:"waste_g"`
	WasteH   float64 `json:"waste_h"`
}

// Failure is one bad print.
type Failure struct {
	JobID   int64     `json:"job_id"`
	Label   string    `json:"label"`
	Name    string    `json:"name"`
	Project string    `json:"project"`
	Plate   string    `json:"plate"`
	End     time.Time `json:"end"`
	Kind    string    `json:"kind"` // failed, canceled, rejected, part (some products of a series)
	// Of a print of a series: the products on the plate and the bad ones.
	Pieces    int     `json:"pieces,omitempty"`
	BadPieces int     `json:"bad_pieces,omitempty"`
	Reason    string  `json:"reason"`
	Progress  int     `json:"progress"` // -1 = unknown
	Grams     float64 `json:"grams"`
	Hours     float64 `json:"hours"`
	PhotoID   int64   `json:"photo_id,omitempty"`
}

// FailureReport is which prints went wrong, where and why.
type FailureReport struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Total      FailSum   `json:"total"`
	NotStarted int       `json:"not_started"` // stopped before anything was printed
	// UnknownBad: copies found bad whose printer is not known (in no other
	// figure but the reasons).
	UnknownBad int       `json:"unknown_bad"`
	Printers   []FailSum `json:"printers"`
	Projects   []FailSum `json:"projects"`
	Materials  []FailSum `json:"materials"`
	Reasons    []FailSum `json:"reasons"`
	List       []Failure `json:"list"` // newest first
}

// NoReason names the bad prints nobody said anything about.
const NoReason = "no reason given"

// PartBad is the reason of a series plate with some bad products on it.
const PartBad = "some products of a series came out bad"

// Failures sums up the prints that ended in [from, to): failed or canceled
// prints and finished ones found bad. A print stopped before it printed
// anything (a refused plate, a farm error at start) is counted apart.
func (m *Manager) Failures(ctx context.Context, from, to time.Time) (*FailureReport, error) {
	info, _, err := m.printerInfo(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := m.store.QualityJobs(ctx, from, to)
	if err != nil {
		return nil, err
	}
	products, err := m.store.ProjectInfos(ctx)
	if err != nil {
		return nil, err
	}
	r := &FailureReport{From: from, To: to, List: []Failure{}}
	r.Total.Name = "Farm"
	type group map[string]*FailSum
	printers, projects, materials, reasons := group{}, group{}, group{}, group{}
	add := func(g group, key string, f func(*FailSum)) {
		s := g[key]
		if s == nil {
			s = &FailSum{Name: key}
			g[key] = s
		}
		f(s)
	}
	for _, j := range jobs {
		if j.Result != "finished" && j.Result != "failed" && j.Result != "canceled" {
			continue // ended unknown: not seen how
		}
		if j.Result != "finished" && j.EndProgress == 0 {
			r.NotStarted++
			continue
		}
		kind := ""
		switch {
		case j.Result == "failed":
			kind = "failed"
		case j.Result == "canceled":
			kind = "canceled"
		case j.Rejected:
			kind = "rejected"
		}
		good, bad := units(j.Result, j.Rejected, j.Pieces, j.Good, j.EndProgress)
		// lost is the part of the print that was for nothing.
		lost := 0.0
		if j.Pieces > 0 {
			lost = float64(bad) / float64(j.Pieces)
			if kind == "" && good == 0 {
				kind = "rejected"
			} else if kind == "" && bad > 0 {
				kind = "part"
			}
		} else if kind != "" {
			lost = 1
		} else if j.BadShare > 0 { // some things on the plate; the print counts as good
			kind, lost = "part", math.Min(j.BadShare, 1)
		}
		grams := math.Max(j.UsedG, 0)
		hours := j.End.Sub(j.Start).Hours()
		countOf := func(s *FailSum, good, bad int, lost float64) {
			s.Prints++
			s.Units += good + bad
			s.BadUnits += bad
			s.WasteG += grams * lost
			s.WasteH += hours * lost
			switch kind {
			case "", "part":
				s.Good++
				return
			case "failed":
				s.Failed++
			case "canceled":
				s.Canceled++
			case "rejected":
				s.Rejected++
			}
			s.Bad++
		}
		count := func(s *FailSum) { countOf(s, good, bad, lost) }
		count(&r.Total)
		label := info[j.PrinterID][0]
		if label == "" {
			label = j.PrinterID
		}
		add(printers, label, count)
		project := j.ProjectName
		if j.ProjectID == 0 || project == "" {
			project = "Not sent by the farm"
		}
		if len(j.Kinds) == 0 {
			add(projects, project, count)
		} else { // each product of a shared plate has its own
			shares := kindShares(j.Kinds)
			for i, k := range j.Kinds {
				if k.Pieces == 0 {
					continue
				}
				name := products[k.ProjectID].Name
				if name == "" {
					name = k.Name
				}
				ok, bad := units(j.Result, j.Rejected, k.Pieces, k.Good, j.EndProgress)
				add(projects, name, func(s *FailSum) { countOf(s, ok, bad, shares[i]*float64(bad)/float64(k.Pieces)) })
			}
		}
		material := Material(j.Material)
		if material == "" {
			material = "unknown"
		}
		add(materials, material, count)
		if kind == "" {
			continue
		}
		reason := j.StopReason
		if kind == "rejected" {
			reason = j.RejectReason
		} else if kind == "part" {
			if reason = PartBad; j.Pieces == 0 {
				reason = j.BadPartsReason
			}
		}
		if reason == "" {
			reason = j.PrinterReason
		}
		if strings.TrimSpace(reason) == "" {
			reason = NoReason
		}
		add(reasons, reason, func(s *FailSum) {
			s.Bad++
			s.WasteG += grams * lost
			s.WasteH += hours * lost
		})
		pieces, badPieces := 0, 0
		if j.Pieces > 0 {
			pieces, badPieces = j.Pieces, bad
		}
		r.List = append(r.List, Failure{JobID: j.ID, Label: label, Name: j.Name, Project: project, Plate: j.PlateName,
			End: j.End, Kind: kind, Reason: reason, Progress: j.EndProgress, Grams: math.Round(grams * lost), Hours: round1(hours * lost),
			Pieces: pieces, BadPieces: badPieces,
			PhotoID: j.PhotoID})
	}
	finish := func(g group) []FailSum {
		out := []FailSum{}
		for _, s := range g {
			finishFail(s)
			out = append(out, *s)
		}
		sort.SliceStable(out, func(a, b int) bool {
			if out[a].Bad != out[b].Bad {
				return out[a].Bad > out[b].Bad
			}
			if out[a].Prints != out[b].Prints {
				return out[a].Prints > out[b].Prints
			}
			return out[a].Name < out[b].Name
		})
		return out
	}
	unknown, err := m.store.BadUnknown(ctx, from, to)
	if err != nil {
		return nil, err
	}
	r.UnknownBad = len(unknown)
	for _, reason := range unknown {
		add(reasons, strings.TrimSpace(reason)+" (printer not known)", func(s *FailSum) { s.Bad++ })
	}
	finishFail(&r.Total)
	r.Printers, r.Projects, r.Materials, r.Reasons = finish(printers), finish(projects), finish(materials), finish(reasons)
	for i, k := 0, len(r.List)-1; i < k; i, k = i+1, k-1 {
		r.List[i], r.List[k] = r.List[k], r.List[i]
	}
	if len(r.List) > 100 {
		r.List = r.List[:100]
	}
	return r, nil
}

func finishFail(s *FailSum) {
	if s.Units > 0 {
		s.Rate = math.Round(float64(s.BadUnits)/float64(s.Units)*1000) / 1000
	}
	s.WasteG, s.WasteH = math.Round(s.WasteG), round1(s.WasteH)
}

// ---------------------------------------------------------------- estimates

// Accuracy compares the slicer's estimate with what happened, for a group.
type Accuracy struct {
	Name  string `json:"name"`
	Model string `json:"model,omitempty"`
	// Time: finished prints with a slicer time whose start and end were seen.
	Prints int     `json:"prints"`
	EstH   float64 `json:"est_h"`
	RealH  float64 `json:"real_h"` // wall time, start to end (heating, checks included)
	Ratio  float64 `json:"ratio"`  // real / est over all of them
	Median float64 `json:"median"` // median of the ratios of single prints
	// Low and High: most prints fall between them (10th and 90th
	// percentile of the ratios; the smallest and largest under 10 prints).
	Low  float64 `json:"low"`
	High float64 `json:"high"`
	// The printer's own print time, where it reports one (Klipper).
	PrinterPrints int     `json:"printer_prints"`
	PrinterRatio  float64 `json:"printer_ratio"`
	// Weight: prints whose filament the printer measured.
	GramPrints int     `json:"gram_prints"`
	EstG       float64 `json:"est_g"`
	UsedG      float64 `json:"used_g"`
	GramRatio  float64 `json:"gram_ratio"`
}

// EstimateJob is one print in the estimate report.
type EstimateJob struct {
	JobID   int64     `json:"job_id"`
	Label   string    `json:"label"`
	Name    string    `json:"name"`
	Plate   string    `json:"plate"`
	End     time.Time `json:"end"`
	EstMin  float64   `json:"est_min"`
	RealMin float64   `json:"real_min"`
	Ratio   float64   `json:"ratio"`
}

// EstimateReport is how close the slicer's time and weight came.
type EstimateReport struct {
	From     time.Time     `json:"from"`
	To       time.Time     `json:"to"`
	Total    Accuracy      `json:"total"`
	Printers []Accuracy    `json:"printers"`
	Models   []Accuracy    `json:"models"`
	Jobs     []EstimateJob `json:"jobs"` // newest first
}

// Estimates compares the slicer's time (and weight, where the printer
// measured it) with the finished prints that ended in [from, to).
func (m *Manager) Estimates(ctx context.Context, from, to time.Time) (*EstimateReport, error) {
	info, order, err := m.printerInfo(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := m.store.QualityJobs(ctx, from, to)
	if err != nil {
		return nil, err
	}
	type acc struct {
		a      Accuracy
		ratios []float64
		pEst   float64
		pReal  float64
	}
	printers, models := map[string]*acc{}, map[string]*acc{}
	total := &acc{a: Accuracy{Name: "Farm"}}
	get := func(g map[string]*acc, key, model string) *acc {
		x := g[key]
		if x == nil {
			x = &acc{a: Accuracy{Name: key, Model: model}}
			g[key] = x
		}
		return x
	}
	r := &EstimateReport{From: from, To: to, Printers: []Accuracy{}, Models: []Accuracy{}, Jobs: []EstimateJob{}}
	for _, j := range jobs {
		if j.Result != "finished" || j.EstTimeS <= 0 {
			continue
		}
		label := info[j.PrinterID][0]
		if label == "" {
			label = j.PrinterID
		}
		model := j.Model
		if model == "" {
			model = info[j.PrinterID][2]
		}
		groups := []*acc{total, get(printers, j.PrinterID, model), get(models, model, "")}
		est := float64(j.EstTimeS) / 3600
		if j.Seen {
			real := j.End.Sub(j.Start).Hours()
			ratio := real / est
			for _, g := range groups {
				g.a.Prints++
				g.a.EstH += est
				g.a.RealH += real
				g.ratios = append(g.ratios, ratio)
				if j.PrinterTimeS > 0 {
					g.a.PrinterPrints++
					g.pEst += est
					g.pReal += float64(j.PrinterTimeS) / 3600
				}
			}
			r.Jobs = append(r.Jobs, EstimateJob{JobID: j.ID, Label: label, Name: j.Name, Plate: j.PlateName, End: j.End,
				EstMin: math.Round(est * 60), RealMin: math.Round(real * 60), Ratio: math.Round(ratio*1000) / 1000})
		}
		if j.PrinterG && j.EstG > 0 && j.UsedG >= 0 {
			for _, g := range groups {
				g.a.GramPrints++
				g.a.EstG += j.EstG
				g.a.UsedG += j.UsedG
			}
		}
	}
	finish := func(x *acc) Accuracy {
		a := x.a
		if a.EstH > 0 {
			a.Ratio = math.Round(a.RealH/a.EstH*1000) / 1000
		}
		if n := len(x.ratios); n > 0 {
			sort.Float64s(x.ratios)
			med := x.ratios[n/2]
			if n%2 == 0 {
				med = (x.ratios[n/2-1] + x.ratios[n/2]) / 2
			}
			a.Median = math.Round(med*1000) / 1000
			lo, hi := 0, n-1
			if n >= 10 {
				lo, hi = n/10, n-1-n/10
			}
			a.Low = math.Round(x.ratios[lo]*1000) / 1000
			a.High = math.Round(x.ratios[hi]*1000) / 1000
		}
		if x.pEst > 0 {
			a.PrinterRatio = math.Round(x.pReal/x.pEst*1000) / 1000
		}
		if a.EstG > 0 {
			a.GramRatio = math.Round(a.UsedG/a.EstG*1000) / 1000
		}
		a.EstH, a.RealH, a.EstG, a.UsedG = round1(a.EstH), round1(a.RealH), math.Round(a.EstG), math.Round(a.UsedG)
		return a
	}
	r.Total = finish(total)
	for _, id := range order {
		if x := printers[id]; x != nil {
			a := finish(x)
			a.Name = info[id][0]
			r.Printers = append(r.Printers, a)
			delete(printers, id)
		}
	}
	for id, x := range printers { // removed printers
		a := finish(x)
		a.Name = id
		r.Printers = append(r.Printers, a)
	}
	for _, x := range models {
		r.Models = append(r.Models, finish(x))
	}
	sort.Slice(r.Models, func(a, b int) bool { return r.Models[a].Name < r.Models[b].Name })
	for i, k := 0, len(r.Jobs)-1; i < k; i, k = i+1, k-1 {
		r.Jobs[i], r.Jobs[k] = r.Jobs[k], r.Jobs[i]
	}
	if len(r.Jobs) > 100 {
		r.Jobs = r.Jobs[:100]
	}
	return r, nil
}
