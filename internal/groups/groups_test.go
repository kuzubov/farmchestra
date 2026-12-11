package groups

import (
	"reflect"
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/store"
)

func farm() []printer.Status {
	return []printer.Status{
		{ID: "k2", Brand: "klipper", ProductName: "Creality K2 Plus"},
		{ID: "h2s", Brand: "bambu", ProductName: "Bambu Lab H2S"},
		{ID: "h2d-1", Brand: "bambu", ProductName: "Bambu Lab H2D"},
		{ID: "h2d-2", Brand: "bambu", Model: "Bambu Lab H2D"},
	}
}

func TestBuild(t *testing.T) {
	gs := Build(farm(), []store.Group{{ID: "grp-1", Name: "Big", PrinterIDs: []string{"h2s", "h2d-1", "gone"}}})
	var ids []string
	for _, g := range gs {
		ids = append(ids, g.ID)
	}
	want := []string{"all", "model:bambu-lab-h2d", "model:bambu-lab-h2s", "model:creality-k2-plus", "grp-1"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	if got := gs[1].PrinterIDs; !reflect.DeepEqual(got, []string{"h2d-1", "h2d-2"}) {
		t.Fatalf("H2D group %v", got)
	}
	if got := gs[4].PrinterIDs; !reflect.DeepEqual(got, []string{"h2s", "h2d-1"}) {
		t.Fatalf("custom group %v (removed printers must be dropped)", got)
	}
}

func TestResolve(t *testing.T) {
	gs := Build(farm(), []store.Group{{ID: "grp-1", Name: "Big", PrinterIDs: []string{"h2s", "h2d-1"}}})
	cases := []struct {
		allow, deny, want []string
	}{
		{[]string{"all"}, nil, []string{"k2", "h2s", "h2d-1", "h2d-2"}},
		{[]string{"all"}, []string{"model:creality-k2-plus"}, []string{"h2s", "h2d-1", "h2d-2"}},
		{[]string{"grp-1", "h2d-2"}, nil, []string{"h2s", "h2d-1", "h2d-2"}},
		{[]string{"model:bambu-lab-h2d"}, []string{"h2d-2"}, []string{"h2d-1"}},
		{[]string{"grp-deleted", "nope"}, nil, []string{}},
		{nil, nil, []string{}},
	}
	for _, c := range cases {
		if got := Resolve(gs, c.allow, c.deny); !reflect.DeepEqual(got, c.want) {
			t.Errorf("allow %v deny %v: got %v, want %v", c.allow, c.deny, got, c.want)
		}
	}
}
