package manage

import (
	"context"
	"math"
	"strings"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Need is filament something wants: a material, a colour (#RRGGBB; ""
// means any colour of the material) and grams. Key is the caller's own name
// for it, given back.
type Need struct {
	Key      string  `json:"key"`
	Material string  `json:"material"`
	Color    string  `json:"color"`
	G        float64 `json:"g"`
}

// CoverLine is a stock line some needs go to: what is left and how much of
// it the needs take together. What the prints running now take (PrintingG) is
// off LeftG here already; the stock itself counts it when they end.
type CoverLine struct {
	StockLine
	NeedG     float64 `json:"need_g"`
	PrintingG float64 `json:"printing_g"`
}

// CoverNeed says where a need goes: Line is the index in Cover.Lines (-1:
// no stock line of that material and colour). A need of any colour goes to
// no line; AnyLeftG is what is left of the material in all colours.
type CoverNeed struct {
	Key      string  `json:"key"`
	Line     int     `json:"line"`
	Any      bool    `json:"any,omitempty"`
	AnyLeftG float64 `json:"any_left_g,omitempty"`
}

// Cover is how the stock covers a list of needs.
type Cover struct {
	Lines []CoverLine `json:"lines"`
	Needs []CoverNeed `json:"needs"`
}

// Cover matches needs to the stock the way prints are counted: the nearest
// line of the material up to useColor.
func (m *Manager) Cover(ctx context.Context, needs []Need) (*Cover, error) {
	st, err := m.Stock(ctx)
	if err != nil {
		return nil, err
	}
	running, err := m.store.FilamentPrinting(ctx)
	if err != nil {
		return nil, err
	}
	return cover(st.Lines, running, needs), nil
}

// lineOf is the stock line filament of a material and colour (#RRGGBB) is of, -1 = none.
func lineOf(lines []StockLine, mat, col string) int {
	best, dist := -1, 0.0
	for i, l := range lines {
		if l.Material != mat {
			continue
		}
		if d, ok := useDistance(l.Color, col); ok && (best < 0 || d < dist) {
			best, dist = i, d
		}
	}
	return best
}

func cover(stock []StockLine, running []store.FilamentUse, needs []Need) *Cover {
	out := &Cover{Lines: []CoverLine{}, Needs: []CoverNeed{}}
	lines := append([]StockLine(nil), stock...)
	printing := make([]float64, len(lines))
	for _, u := range running {
		if i := lineOf(lines, Material(u.Material), colorlab.Hex(u.Color)); i >= 0 && !lines[i].Done {
			printing[i] += u.Grams
		}
	}
	for i := range lines {
		printing[i] = math.Round(printing[i])
		lines[i].LeftG -= printing[i]
	}
	index := map[int]int{} // stock line -> out line
	for _, n := range needs {
		mat := Material(n.Material)
		cn := CoverNeed{Key: n.Key, Line: -1}
		col := strings.TrimSpace(n.Color)
		if col == "" {
			cn.Any = true
			for _, l := range lines {
				if l.Material == mat {
					cn.AnyLeftG += l.LeftG
				}
			}
			out.Needs = append(out.Needs, cn)
			continue
		}
		if best := lineOf(lines, mat, colorlab.Hex(col)); best >= 0 {
			k, ok := index[best]
			if !ok {
				k = len(out.Lines)
				index[best] = k
				out.Lines = append(out.Lines, CoverLine{StockLine: lines[best], PrintingG: printing[best]})
			}
			out.Lines[k].NeedG += n.G
			cn.Line = k
		}
		out.Needs = append(out.Needs, cn)
	}
	return out
}
