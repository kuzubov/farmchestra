package queue

import (
	"context"

	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// The spare percent of a new series can come from what the product did before:
// how many of the products on the plates of its last series were bad.

const (
	scrapPrints = 20 // the newest prints looked at: a fault repaired since fades
	// The least that says anything.
	scrapMinPrints = 3
	scrapMinPieces = 10
)

// Scrap is how many products of a variant came out bad in its last series.
type Scrap struct {
	Prints int `json:"prints"`
	Pieces int `json:"pieces"`
	Bad    int `json:"bad"`
	// Spare is the spare percent that covers it; nil = too few prints to tell.
	Spare *int `json:"spare,omitempty"`
}

// Scrap looks at the last prints of series that made a variant. A print that
// failed or was stopped counts the products it did not give.
func (q *Queue) Scrap(ctx context.Context, project int64, variant string) (*Scrap, error) {
	prints, err := q.store.SerialPrints(ctx)
	if err != nil {
		return nil, err
	}
	return scrapOf(prints, project, variant), nil
}

func scrapOf(prints []store.SerialPrint, project int64, variant string) *Scrap {
	s := &Scrap{}
	add := func(pieces, good int) {
		if pieces > 0 && s.Prints < scrapPrints {
			s.Prints++
			s.Pieces += pieces
			s.Bad += max(0, pieces-good)
		}
	}
	for _, p := range prints {
		if len(p.Kinds) == 0 {
			if p.ProjectID == project && projects.VariantOf(p.Path) == variant {
				add(p.Pieces, p.Good)
			}
			continue
		}
		pieces, good := 0, 0
		for _, k := range p.Kinds {
			if k.ProjectID == project && k.Variant == variant {
				pieces, good = pieces+k.Pieces, good+k.Good
			}
		}
		add(pieces, good)
	}
	if s.Prints >= scrapMinPrints && s.Pieces >= scrapMinPieces {
		n := min(maxSpare, (s.Bad*100+s.Pieces-1)/s.Pieces) // rounded up
		s.Spare = &n
	}
	return s
}
