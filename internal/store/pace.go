package store

import (
	"context"
	"sort"
	"time"
)

// PrinterPace is how a printer keeps to the slicer's time.
type PrinterPace struct {
	// Factor is the real time of a print over the slicer's estimate (the
	// median of the recent finished prints; 1 when none are known). The real
	// time runs from the print's start to its end, so it holds the printer's
	// preparation (heating, levelling) as well.
	Factor float64
	Prints int // prints the factor is taken from
	// Open is the print running now when the farm knows its estimate.
	OpenStarted time.Time
	OpenEstS    int
}

// paceLast is how many recent prints of a printer set its factor.
const paceLast = 10

// paceMinS: shorter prints say little (the preparation outweighs them).
const paceMinS = 20 * 60

// PrinterPaces returns the pace of every printer that has printed from the
// farm, by printer id.
func (s *Store) PrinterPaces(ctx context.Context) (map[string]PrinterPace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT printer_id, started_at, ended_at, result, est_time_s
		FROM print_jobs WHERE source = ? AND est_time_s > 0 AND start_unseen = 0 AND end_unseen = 0
			AND (ended_at = '' OR result = 'finished')
		ORDER BY id DESC LIMIT 2000`, SourceFarm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ratios := map[string][]float64{}
	out := map[string]PrinterPace{}
	for rows.Next() {
		var id, started, ended, result string
		var est int
		if err := rows.Scan(&id, &started, &ended, &result, &est); err != nil {
			return nil, err
		}
		a := parseTS(started)
		if ended == "" {
			if p := out[id]; p.OpenEstS == 0 {
				p.OpenStarted, p.OpenEstS = a, est
				out[id] = p
			}
			continue
		}
		b := parseTS(ended)
		if est < paceMinS || a.IsZero() || !b.After(a) || len(ratios[id]) >= paceLast {
			continue
		}
		r := b.Sub(a).Seconds() / float64(est)
		if r < 0.5 || r > 2 { // a print that waited or was cut short
			continue
		}
		ratios[id] = append(ratios[id], r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, rs := range ratios {
		sort.Float64s(rs)
		p := out[id]
		p.Factor, p.Prints = rs[len(rs)/2], len(rs)
		if len(rs)%2 == 0 {
			p.Factor = (rs[len(rs)/2-1] + rs[len(rs)/2]) / 2
		}
		out[id] = p
	}
	for id, p := range out {
		if p.Factor == 0 {
			p.Factor = 1
			out[id] = p
		}
	}
	return out, nil
}
