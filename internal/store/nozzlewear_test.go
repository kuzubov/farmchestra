package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestWearFactor(t *testing.T) {
	rules := DefaultWearRules
	for _, c := range []struct {
		texts []string
		want  float64
	}{
		{[]string{"PLA", "PLA Glow", ""}, 3},
		{[]string{"PLA", "", "Bambu PLA-CF @BBL H2D"}, 3},
		{[]string{"PETG", "PETG HF", ""}, 1},
		{[]string{"PLA", "Matte", "Generic PLA"}, 1},
		{[]string{"PACF", "", ""}, 1}, // "CF" must be a whole word
	} {
		if got := wearFactor(rules, c.texts...); got != c.want {
			t.Errorf("%v: %v, want %v", c.texts, got, c.want)
		}
	}
}

func TestWearRulesSaved(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if r, _ := st.WearRules(ctx); len(r) != 2 {
		t.Fatalf("defaults %+v", r)
	}
	if err := st.SetWearRules(ctx, []WearRule{{Match: "GF", Factor: 0}}); err == nil {
		t.Fatal("factor 0 taken")
	}
	if err := st.SetWearRules(ctx, []WearRule{{Match: " Marble ", Factor: 2}}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.WearRules(ctx); len(r) != 1 || r[0].Match != "Marble" {
		t.Fatalf("saved %+v", r)
	}
	if err := st.SetWearRules(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.WearRules(ctx); len(r) != 0 {
		t.Fatalf("emptied %+v", r)
	}
}
