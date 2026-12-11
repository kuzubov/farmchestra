package manage

import (
	"context"
	"strings"

	"github.com/kuzubov/farmchestra/internal/colorlab"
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
// it the needs take together.
type CoverLine struct {
	StockLine
	NeedG float64 `json:"need_g"`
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
	return cover(st.Lines, needs), nil
}

func cover(lines []StockLine, needs []Need) *Cover {
	out := &Cover{Lines: []CoverLine{}, Needs: []CoverNeed{}}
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
		col = colorlab.Hex(col)
		best, dist := -1, 0.0
		for i, l := range lines {
			if l.Material != mat {
				continue
			}
			if d := colorlab.Distance(l.Color, col); d <= useColor && (best < 0 || d < dist) {
				best, dist = i, d
			}
		}
		if best >= 0 {
			k, ok := index[best]
			if !ok {
				k = len(out.Lines)
				index[best] = k
				out.Lines = append(out.Lines, CoverLine{StockLine: lines[best]})
			}
			out.Lines[k].NeedG += n.G
			cn.Line = k
		}
		out.Needs = append(out.Needs, cn)
	}
	return out
}
