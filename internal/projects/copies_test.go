package projects

import (
	"regexp"
	"strings"
	"testing"
)

func TestMostCopies(t *testing.T) {
	for limit := 1; limit <= 60; limit++ {
		for real := 1; real <= limit+3; real++ {
			for _, good := range []bool{true, false} { // does the first plate tell the real number
				tries := 0
				got, err := mostCopies(limit, func(n int) (bool, int, error) {
					if tries++; n < 2 || n > limit || tries > 30 {
						t.Fatalf("limit %d, real %d: try %d with %d copies", limit, real, tries, n)
					}
					if n <= real {
						return true, n, nil
					}
					if good {
						return false, real, nil
					}
					return false, real / 2, nil
				})
				if want := min(real, limit); err != nil || got != want {
					t.Fatalf("limit %d, real %d: got %d, %v", limit, real, got, err)
				}
				if good && real < limit && tries > 7 {
					t.Errorf("limit %d, real %d: %d tries", limit, real, tries)
				}
			}
		}
	}
}

const copyModel = `<model>
 <build p:UUID="b">
  <item objectid="2" p:UUID="00000002-0000" transform="1 0 0 0 1 0 0 0 1 10 10 0" printable="1"/>
  <item objectid="2" p:UUID="00000003-0000" transform="1 0 0 0 1 0 0 0 1 20 10 0" printable="1"/>
  <item objectid="4" p:UUID="00000004-0000" printable="1"/>
 </build>
</model>`

func instanceText(obj, inst, ident string) string {
	return `    <model_instance>
      <metadata key="object_id" value="` + obj + `"/>
      <metadata key="instance_id" value="` + inst + `"/>
      <metadata key="identify_id" value="` + ident + `"/>
    </model_instance>
`
}

func TestCopyBuild(t *testing.T) {
	settings := "<config>\n  <plate>\n    <metadata key=\"plater_id\" value=\"1\"/>\n" +
		instanceText("2", "0", "100") + instanceText("2", "1", "120") + instanceText("4", "0", "90") + "  </plate>\n</config>"
	model, plates, err := copyBuild([]byte(copyModel), []byte(settings), 3)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(buildItemRe.FindAll(model, -1)); n != 9 {
		t.Fatalf("%d items", n)
	}
	on, count, _ := plateMap(plates)
	if len(on) != 9 || count != 1 || on[instance{"2", 5}] != 1 || on[instance{"4", 2}] != 1 {
		t.Fatalf("instances %v on %d plates", on, count)
	}
	for _, re := range []string{`p:UUID="0?[0-9a-f-]{12,}"`, `identify_id" value="\d+"`} {
		seen := map[string]bool{}
		for _, id := range regexp.MustCompile(re).FindAllString(string(model)+string(plates), -1) {
			if seen[id] {
				t.Errorf("%s twice", id)
			}
			seen[id] = true
		}
		if len(seen) != 9 {
			t.Errorf("%d ids for %s", len(seen), re)
		}
	}
	// An object outside the plate: the layout is not the farm's to make.
	if _, _, err := copyBuild([]byte(copyModel), []byte(strings.Replace(settings, instanceText("4", "0", "90"), "", 1)), 2); err == nil {
		t.Error("an object off the plate was accepted")
	}
}

func TestLayoutTime(t *testing.T) {
	l := Layout{Max: 5, TimeS1: 1920, TimeSMax: 7800, WeightG1: 8, WeightGMax: 40}
	if l.Time(1) != 1920 || l.Time(5) != 7800 || l.Time(3) != 4860 || l.Weight(2) != 16 {
		t.Fatalf("%d %d %d %v", l.Time(1), l.Time(5), l.Time(3), l.Weight(2))
	}
	if one := (Layout{Max: 1, TimeS1: 60, TimeSMax: 60}); one.Time(1) != 60 || one.Time(4) != 60 {
		t.Fatal("one copy")
	}
}
