package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// WearRule makes a filament wear nozzles faster than plain PLA: its grams
// count Factor times toward a nozzle's kilogram limit. Match is looked for in
// the filament's material, spool brand and slicer preset, case ignored: a
// short one (3 letters or less, e.g. "CF") must be a whole word ("PLA-CF"),
// a longer one may be part of a word ("Glow" in "PLA Glow").
type WearRule struct {
	Match  string  `json:"match"`
	Factor float64 `json:"factor"`
}

const wearRulesKey = "nozzles.wear_rules"

// DefaultWearRules: glow-in-the-dark and carbon-fibre filaments wear a
// nozzle about three times as fast (the owner may change them).
var DefaultWearRules = []WearRule{{Match: "Glow", Factor: 3}, {Match: "CF", Factor: 3}}

// WearRules returns the owner's rules, or the default ones when none are set.
func (s *Store) WearRules(ctx context.Context) ([]WearRule, error) {
	v, err := s.Setting(ctx, wearRulesKey)
	if err != nil {
		return nil, err
	}
	if v == "" {
		return append([]WearRule(nil), DefaultWearRules...), nil
	}
	var out []WearRule
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetWearRules keeps the rules (an empty list: every filament counts once).
func (s *Store) SetWearRules(ctx context.Context, rules []WearRule) error {
	if len(rules) > 50 {
		return errors.New("too many rules")
	}
	seen := map[string]bool{}
	for i := range rules {
		r := &rules[i]
		r.Match = strings.TrimSpace(r.Match)
		k := strings.ToUpper(r.Match)
		switch {
		case r.Match == "" || len(r.Match) > 40:
			return fmt.Errorf("rule %d: say what to look for (up to 40 letters)", i+1)
		case r.Factor <= 0 || r.Factor > 20:
			return fmt.Errorf("rule %d: the factor must be above 0 and at most 20", i+1)
		case seen[k]:
			return fmt.Errorf("%q is named twice", r.Match)
		}
		seen[k] = true
	}
	if rules == nil {
		rules = []WearRule{}
	}
	b, _ := json.Marshal(rules)
	return s.SetSetting(ctx, wearRulesKey, string(b))
}

// wearFactor is the largest factor of the rules that match the filament
// (material, spool brand, preset); 1 when none does.
func wearFactor(rules []WearRule, texts ...string) float64 {
	all := strings.ToUpper(strings.Join(texts, " "))
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(all, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		words[w] = true
	}
	f := 1.0
	for _, r := range rules {
		m := strings.ToUpper(strings.TrimSpace(r.Match))
		if m == "" {
			continue
		}
		hit := words[m]
		if len(m) > 3 {
			hit = strings.Contains(all, m)
		}
		if hit && r.Factor > f {
			f = r.Factor
		}
	}
	return f
}
