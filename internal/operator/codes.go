package operator

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// codesKey is the settings key of the Creality material codes the farm learned.
const codesKey = "operator.creality_codes"

// A Creality CFS slot is set by a material code (e.g. "001001" for PLA), not
// by a name. The farm learns the code of each material from the slots the
// printers report, so a slot can be set to a material by its name.

// materialKey is the material a code is kept under: "pla" and "PLA" are one.
func materialKey(t string) string { return strings.ToUpper(strings.TrimSpace(t)) }

// learnCodes remembers the codes of the identified slots of a Creality
// printer; s.mu is held.
func (s *Service) learnCodesLocked(st printer.Status) {
	if st.Brand == "bambu" {
		return
	}
	changed := false
	for _, t := range st.Trays {
		if t.Empty || t.Unidentified || t.Unverified || t.Type == "" || t.ProfileID == "" || t.Unit < 0 {
			continue
		}
		k := materialKey(t.Type)
		if s.codes[k] != t.ProfileID {
			s.codes[k] = t.ProfileID
			changed = true
		}
	}
	if changed && s.store != nil {
		b, _ := json.Marshal(s.codes)
		if err := s.store.SetSetting(context.Background(), codesKey, string(b)); err != nil {
			s.log.Error("operator: save material codes", "err", err)
		}
	}
}

// loadCodes reads the learned material codes.
func (s *Service) loadCodes(ctx context.Context) {
	v, err := s.store.Setting(ctx, codesKey)
	if err != nil || v == "" {
		return
	}
	m := map[string]string{}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		s.log.Error("operator: read material codes", "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range m {
		s.codes[materialKey(k)] = c
	}
}

// CrealityCode is the learned material code of a material ("" = not known yet).
func (s *Service) CrealityCode(material string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.codes[materialKey(material)]
}
