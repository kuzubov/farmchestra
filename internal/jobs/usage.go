package jobs

import (
	"context"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

// recordUsage stores what the printer reported at the end of a print and the
// filament used per filament of the file. Only a printer's own count is taken
// as fact (Klipper reports the length it fed); otherwise the slicer's estimate
// stands, scaled by the progress when the print was stopped.
func (t *Tracker) recordUsage(ctx context.Context, jobID int64, result string, st printer.Status) {
	t.usageMu.Lock()
	defer t.usageMu.Unlock()
	u, err := t.store.JobUsageOf(ctx, jobID)
	if err != nil || u == nil {
		return
	}
	usedM := -1.0
	if st.FilamentUsedMM > 0 {
		usedM = st.FilamentUsedMM / 1000
	}
	progress := -1
	if st.Online {
		progress = st.Progress
	}
	used := usedFilament(u.Filaments, result, usedM, progress)
	for i := range used {
		used[i].RemainEndG, used[i].RemainEndPct = -1, -1
		if !st.Online {
			continue
		}
		for _, tr := range st.Trays {
			if tr.Unit == used[i].Unit && tr.Slot == used[i].Slot && tr.ExtID == used[i].ExtID {
				used[i].RemainEndG, used[i].RemainEndPct = store.TrayRemain(tr)
			}
		}
	}
	if err := t.store.SetJobOutcome(ctx, jobID, st.PrintTimeS, usedM, progress, used); err != nil {
		t.log.Error("job usage", "job", jobID, "err", err)
		return
	}
	var g float64
	for _, f := range used {
		g += f.UsedG
	}
	t.log.Info("job usage", "job", jobID, "printer_time_s", st.PrintTimeS, "printer_used_m", usedM,
		"progress", progress, "used_g", g)
}

// usedFilament works out the filament used per filament of the file.
// printerM is the total length the printer reported (-1 = none): it is split
// over the filaments by the slicer's lengths, and turned into grams with the
// slicer's grams per metre of each.
func usedFilament(fs []store.JobFilament, result string, printerM float64, progress int) []store.JobFilament {
	var estM float64
	for _, f := range fs {
		estM += f.EstM
	}
	out := make([]store.JobFilament, 0, len(fs))
	for _, f := range fs {
		f.UsedG, f.UsedM, f.UsedSource = -1, -1, ""
		switch {
		case printerM >= 0 && estM > 0:
			f.UsedM = printerM * f.EstM / estM
			f.UsedG = 0
			if f.EstM > 0 {
				f.UsedG = f.UsedM * f.EstG / f.EstM
			}
			f.UsedSource = store.UsedPrinter
		case result == "finished":
			f.UsedG, f.UsedM, f.UsedSource = f.EstG, f.EstM, store.UsedSlicer
		case (result == "failed" || result == "canceled") && progress >= 0:
			k := float64(min(progress, 100)) / 100
			f.UsedG, f.UsedM, f.UsedSource = f.EstG*k, f.EstM*k, store.UsedSlicerPartial
		}
		out = append(out, f)
	}
	return out
}
