package operator

import (
	"context"
	"encoding/json"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// dismissedKey is the settings key of the printer errors the operator hid.
const dismissedKey = "operator.dismissed_errors"

// Dismiss hides an error a printer keeps reporting although nothing is to be
// done (an AMS that switched to a backup spool by itself). It comes back when
// the printer reports it again after it went away; other errors still show.
func (s *Service) Dismiss(printerID, code string) {
	s.mu.Lock()
	if s.dismissed == nil {
		s.dismissed = map[string]map[string]time.Time{}
	}
	if s.dismissed[printerID] == nil {
		s.dismissed[printerID] = map[string]time.Time{}
	}
	s.dismissed[printerID][code] = time.Now()
	s.mu.Unlock()
	s.saveDismissed()
	s.log.Info("operator hid a printer error", "printer", printerID, "code", code)
}

// forgetAfter: a hidden error the printer has not reported for this long is
// forgotten (shows again when it comes back). Not at once: printers drop an
// error from a report now and then.
const forgetAfter = 2 * time.Minute

// hiddenCodes are the errors of a printer the operator hid.
func (s *Service) hiddenCodes(st printer.Status) map[string]bool {
	s.mu.Lock()
	d := s.dismissed[st.ID]
	if len(d) == 0 {
		s.mu.Unlock()
		return nil
	}
	now := map[string]bool{}
	if st.PrintError != "" {
		now[st.PrintError] = true
	}
	for _, e := range st.Errors {
		now[e.Code] = true
	}
	changed := false
	out := map[string]bool{}
	for c, seen := range d {
		switch {
		case now[c]:
			d[c] = time.Now()
			out[c] = true
		case time.Since(seen) > forgetAfter:
			delete(d, c)
			changed = true
		default:
			out[c] = true
		}
	}
	if len(d) == 0 {
		delete(s.dismissed, st.ID)
	}
	s.mu.Unlock()
	if changed {
		s.saveDismissed()
	}
	return out
}

func (s *Service) saveDismissed() {
	s.mu.Lock()
	b, _ := json.Marshal(s.dismissed)
	s.mu.Unlock()
	if err := s.store.SetSetting(context.Background(), dismissedKey, string(b)); err != nil {
		s.log.Warn("operator: save hidden errors", "err", err)
	}
}

func (s *Service) loadDismissed(ctx context.Context) {
	v, err := s.store.Setting(ctx, dismissedKey)
	if err != nil || v == "" {
		return
	}
	var d map[string]map[string]time.Time
	if json.Unmarshal([]byte(v), &d) == nil {
		s.mu.Lock()
		s.dismissed = d
		s.mu.Unlock()
	}
}
