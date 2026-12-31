package manage

import (
	"slices"
	"strings"

	"github.com/kuzubov/farmchestra/internal/store"
)

// The reports count units: a print of a series gives finished products, some
// of them bad, any other print is one plate. A plate shared by several
// products belongs to each of them by the weight of its pieces.

// units are the good and the bad ones of an ended print. pieces, good: see
// store.CostJob. A print stopped before it printed anything spoiled nothing.
func units(result string, rejected bool, pieces, good, progress int) (ok, bad int) {
	switch {
	case pieces == 0 && result == "finished" && !rejected:
		return 1, 0
	case pieces == 0:
		return 0, 1
	case result != "finished" && progress == 0:
		return 0, 0
	case rejected:
		return 0, pieces
	}
	return good, max(0, pieces-good)
}

// wentWell tells whether a print counts as a good one: it finished and gave
// something to use.
func wentWell(result string, rejected bool, pieces, good int) bool {
	return result == "finished" && !rejected && (pieces == 0 || good > 0)
}

// jobPart is what one product has of a print.
type jobPart struct {
	store.CostJob
	share   float64 // of the time, the filament and the money
	first   bool    // the first part of its print
	good    bool    // the whole print went well (see wentWell)
	variant string  // name of the variant
}

// units of a print of only some things of a plate are none: it completes a
// plate that is already counted, and its cost belongs to that one.
func (j jobPart) units() (ok, bad int) {
	if j.Only {
		return 0, 0
	}
	return units(j.Result, j.Rejected, j.Pieces, j.Good, j.Progress)
}

// partsOf splits the prints that made several products. files gives the slicer
// projects of a product (path -> plates).
func partsOf(jobs []store.CostJob, info map[int64]store.ProjectInfo, files func(int64) map[string]int) []jobPart {
	var out []jobPart
	for _, j := range jobs {
		well := wentWell(j.Result, j.Rejected, j.Pieces, j.Good)
		if len(j.Kinds) == 0 {
			out = append(out, jobPart{CostJob: j, share: 1, first: true, good: well, variant: variantOf(j.ProjectPath, j.Name)})
			continue
		}
		shares := kindShares(j.Kinds)
		first := true
		for i, k := range j.Kinds {
			if k.Pieces == 0 {
				continue
			}
			p := jobPart{CostJob: j, share: shares[i], first: first, good: well}
			first = false
			p.Kinds, p.Pieces, p.Good = nil, k.Pieces, k.Good
			p.Plate, p.PlateName = 1, ""
			if k.ProjectID > 0 {
				of := info[k.ProjectID]
				p.ProjectID, p.ProjectName, p.Category, p.OneOff, p.ProjectGone = k.ProjectID, of.Name, of.Category, of.OneOff, of.Gone
				if p.ProjectName == "" {
					p.ProjectName = k.Name
				}
				p.ProjectPath = variantFile(files(k.ProjectID), k.Variant)
				p.variant = variantOf(p.ProjectPath, k.Variant)
			}
			if p.variant == "" {
				p.variant = k.Name
			}
			out = append(out, p)
		}
	}
	return out
}

// kindShares is the part of a print each kind has: by the weight of its
// pieces, by their number when a weight is not known.
func kindShares(kinds []store.JobKind) []float64 {
	out := make([]float64, len(kinds))
	weighed := !slices.ContainsFunc(kinds, func(k store.JobKind) bool { return k.Pieces > 0 && k.PieceG <= 0 })
	sum := 0.0
	for i, k := range kinds {
		out[i] = float64(k.Pieces)
		if weighed {
			out[i] *= k.PieceG
		}
		sum += out[i]
	}
	for i := range out {
		if sum > 0 {
			out[i] /= sum
		}
	}
	return out
}

// variantFile is the slicer project of a variant ("" = the main one): the
// first by name, "" when there is none.
func variantFile(files map[string]int, variant string) string {
	best := ""
	for p := range files {
		parts := strings.Split(p, "/")
		own := ""
		if len(parts) >= 3 && parts[0] == "slicer" {
			own = parts[1]
		}
		if own == variant && (best == "" || p < best) {
			best = p
		}
	}
	return best
}
