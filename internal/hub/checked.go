package hub

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/kuzubov/farmchestra/internal/hms"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// Some errors stay in the printer's list after their cause is gone: an H2S
// kept "homing failed" while it was idle and its bed empty again, until the
// next homing. The farm sends nothing to a printer with a critical error, so
// a person can say that they checked it. The error is then a reminder on that
// printer (level info) until the printer drops it or stops with a new error.
const checkedKey = "errors.checked" // setting: printer -> code -> when

// Errors of CheckError.
var (
	ErrNoSuchError = errors.New("the printer does not report this error now")
	ErrPrinterBusy = errors.New("the printer is busy: look at it when it has stopped")
)

// LoadChecked reads which errors a person has checked.
func (h *Hub) LoadChecked(ctx context.Context) {
	if h.store == nil {
		return
	}
	v, err := h.store.Setting(ctx, checkedKey)
	if err != nil || v == "" {
		return
	}
	m := map[string]map[string]time.Time{}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		h.log.Error("checked errors", "err", err)
		return
	}
	h.mu.Lock()
	h.checked = m
	h.mu.Unlock()
}

// CheckError records that a person looked at a printer that reports code and
// found it fit to print.
func (h *Hub) CheckError(id, code string) error {
	h.mu.Lock()
	s, ok := h.status[id]
	found := ok && code != "" && s.PrintError == code
	for _, e := range s.Errors {
		found = found || e.Code == code
	}
	switch {
	case !found:
		h.mu.Unlock()
		return ErrNoSuchError
	case s.Busy():
		h.mu.Unlock()
		return ErrPrinterBusy
	}
	if h.checked == nil {
		h.checked = map[string]map[string]time.Time{}
	}
	if h.checked[id] == nil {
		h.checked[id] = map[string]time.Time{}
	}
	h.checked[id][code] = time.Now()
	h.saveChecked()
	h.enrich(&s)
	h.status[id] = s
	h.mu.Unlock()
	h.emit([]printer.Event{{PrinterID: id, Time: time.Now(), Kind: "error_checked",
		Message: "a person checked the printer after error " + code, Data: map[string]any{"code": code}}})
	h.broadcast(Message{Type: "status", Printer: &s})
	return nil
}

// dropChecked forgets the errors the printer does not report any more, and all
// of them when it stops with a new error: somebody has to look again. Caller
// holds h.mu.
func (h *Hub) dropChecked(prev, s printer.Status) {
	list := h.checked[s.ID]
	if len(list) == 0 || !s.Online {
		return
	}
	now := map[string]bool{s.PrintError: true}
	for _, e := range s.Errors {
		now[e.Code] = true
	}
	again := prev.Online && s.PrintError != "" && s.PrintError != prev.PrintError
	changed := false
	for code := range list {
		if again || (s.ErrorsKnown && !now[code]) {
			delete(list, code)
			changed = true
		}
	}
	if len(list) == 0 {
		delete(h.checked, s.ID)
	}
	if changed {
		h.saveChecked()
	}
}

// checkedLevel is the level of an error on a printer. Caller holds h.mu.
func (h *Hub) checkedLevel(id, code string, l hms.Level) (hms.Level, bool) {
	if _, ok := h.checked[id][code]; ok && (l == hms.Critical || l == hms.Warning) {
		return hms.Info, true
	}
	return l, false
}

func (h *Hub) saveChecked() {
	if h.store == nil {
		return
	}
	b, err := json.Marshal(h.checked)
	if err == nil {
		err = h.store.SetSetting(context.Background(), checkedKey, string(b))
	}
	if err != nil {
		h.log.Error("checked errors", "err", err)
	}
}
