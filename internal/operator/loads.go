package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// LoadItem is one spool the operator is called to put into a slot.
type LoadItem struct {
	Unit      int     `json:"unit"`
	Slot      int     `json:"slot"`
	SlotName  string  `json:"slot_name"`
	Material  string  `json:"material"`
	Color     string  `json:"color"`      // RRGGBB, the stock line's colour when there is one
	ColorName string  `json:"color_name"` // e.g. "white" (from the stock)
	ProfileID string  `json:"profile_id,omitempty"`
	Out       string  `json:"out,omitempty"` // what is in the slot now and comes out
	Grams     float64 `json:"grams,omitempty"`
}

// LoadCall is a person in the queue calling the operator to a free printer:
// the next plate of a task needs filament the printer does not hold. It is
// kept until the operator says the spools are in, it is cancelled, or the
// printer starts a print. Kept in the database (settings).
type LoadCall struct {
	ID        string     `json:"id"`
	PrinterID string     `json:"printer_id"`
	TaskID    int64      `json:"task_id,omitempty"`
	TaskName  string     `json:"task_name,omitempty"`
	Plate     int        `json:"plate,omitempty"`
	Items     []LoadItem `json:"items"`
	At        time.Time  `json:"at"`
}

// ErrNoLoad: no such call.
var ErrNoLoad = errors.New("no such operator call")

const loadsKey = "operator.load_calls"

// AddLoad keeps a call; one call per printer, a new one replaces the old.
func (s *Service) AddLoad(ctx context.Context, c LoadCall) (LoadCall, error) {
	if c.PrinterID == "" || len(c.Items) == 0 {
		return c, errors.New("need a printer and at least one spool")
	}
	if len(c.Items) > 32 {
		return c, errors.New("too many spools")
	}
	seen := map[[2]int]bool{}
	for i := range c.Items {
		it := &c.Items[i]
		it.Material = strings.ToUpper(strings.TrimSpace(it.Material))
		it.Color = strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(it.Color), "#"))
		if it.Material == "" || len(it.Color) < 6 {
			return c, fmt.Errorf("spool %d: need a material and a colour", i+1)
		}
		it.Color = it.Color[:6]
		k := [2]int{it.Unit, it.Slot}
		if seen[k] {
			return c, fmt.Errorf("slot %s is named twice", it.SlotName)
		}
		seen[k] = true
	}
	c.At = time.Now().UTC()
	c.ID = fmt.Sprintf("load:%s:%d", c.PrinterID, c.At.UnixMilli())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads[c.PrinterID] = &c
	s.saveLoadsLocked(ctx)
	s.log.Info("operator: called to load spools", "printer", c.PrinterID, "task", c.TaskID, "plate", c.Plate, "spools", len(c.Items))
	return c, nil
}

// DropLoad forgets a call (done or cancelled).
func (s *Service) DropLoad(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p, c := range s.loads {
		if c.ID == id {
			delete(s.loads, p)
			s.saveLoadsLocked(ctx)
			return nil
		}
	}
	return ErrNoLoad
}

// Loads are the open calls, oldest first.
func (s *Service) Loads() []LoadCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []LoadCall{}
	for _, c := range s.loads {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// dropLoadOnPrint forgets the call of a printer that started a print: what
// it was called for is over (the printer's report wins).
func (s *Service) dropLoadOnPrint(ctx context.Context, st printer.Status) {
	if !busy(st.State) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.loads[st.ID]; ok && time.Since(c.At) > 30*time.Second {
		delete(s.loads, st.ID)
		s.saveLoadsLocked(ctx)
		s.log.Info("operator: load call closed, the printer prints", "printer", st.ID)
	}
}

func (s *Service) saveLoadsLocked(ctx context.Context) {
	if s.store == nil {
		return
	}
	list := []LoadCall{}
	for _, c := range s.loads {
		list = append(list, *c)
	}
	b, _ := json.Marshal(list)
	if err := s.store.SetSetting(ctx, loadsKey, string(b)); err != nil {
		s.log.Error("operator: save load calls", "err", err)
	}
}

func (s *Service) loadLoads(ctx context.Context) {
	v, err := s.store.Setting(ctx, loadsKey)
	if err != nil || v == "" {
		return
	}
	var list []LoadCall
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		s.log.Error("operator: read load calls", "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range list {
		s.loads[list[i].PrinterID] = &list[i]
	}
}
