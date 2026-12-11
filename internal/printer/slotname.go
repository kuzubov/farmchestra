package printer

// SlotName is the name a person sees on the unit for an AMS/CFS slot: Bambu
// names units by letter and slots by number (A1..A4, B1..), Creality the other
// way round (1A..1D, 2A..). An external spool is "Ext".
func SlotName(st Status, t Tray) string {
	if t.Unit < 0 {
		return "Ext"
	}
	idx := 0
	for i, u := range st.AMS {
		if u.ID == t.Unit {
			idx = i
		}
	}
	if st.Brand == "creality" {
		return string(rune('1'+idx)) + string(rune('A'+t.Slot))
	}
	return string(rune('A'+idx)) + string(rune('1'+t.Slot))
}
