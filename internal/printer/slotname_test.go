package printer

import "testing"

func TestSlotName(t *testing.T) {
	bambu := Status{Brand: "bambu", AMS: []AMSUnit{{ID: 0}, {ID: 1}}}
	k2 := Status{Brand: "creality", AMS: []AMSUnit{{ID: 0}, {ID: 1}}}
	for _, c := range []struct {
		st   Status
		t    Tray
		want string
	}{
		{bambu, Tray{Unit: 0, Slot: 2}, "A3"},
		{bambu, Tray{Unit: 1, Slot: 0}, "B1"},
		{k2, Tray{Unit: 0, Slot: 2}, "1C"},
		{k2, Tray{Unit: 1, Slot: 3}, "2D"},
		{k2, Tray{Unit: -1}, "Ext"},
	} {
		if got := SlotName(c.st, c.t); got != c.want {
			t.Errorf("%+v: %q, want %q", c.t, got, c.want)
		}
	}
}
