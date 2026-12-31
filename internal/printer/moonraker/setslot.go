package moonraker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/kuzubov/farmchestra/internal/colorlab"
	"github.com/kuzubov/farmchestra/internal/printer"
)

// The Creality CFS takes a slot description on the printer's own websocket
// (port 9999), the way its screen sets it: {"method":"set","params":
// {"modifyMaterial":{...}}}. There is no reply; the status report shows the
// new description. The write replaces the whole slot (fields left out are
// reset), and temperatures must be numbers with a fraction (an integer is
// stored as 0). Found live on a K2 Plus 2026-12-07.
const crealityWSPort = 9999

// slotTemps are the nozzle temperature range the CFS gets for a material
// when the setting has none (the values the K2 screen uses).
var slotTemps = map[string][2]float64{
	"PLA":  {190, 240},
	"PETG": {220, 270},
	"ABS":  {240, 280},
	"ASA":  {240, 280},
	"TPU":  {200, 240},
	"PA":   {260, 300},
	"PC":   {260, 300},
}

// The CFS looks a material code up in its own catalogue by vendor and name:
// a code written with another vendor or name is dropped (the slot shows code
// 0). So a slot is written with the vendor and name the printer uses for that
// code: read from its other slots (boxsInfo) or, failing that, from this list
// (as the K2 screen writes them, seen live).
var knownCodes = map[string]codeName{
	"01001": {"Creality", "Hyper PLA"},
}

type codeName struct{ vendor, name string }

// normCode is a material code without the leading 0 the report adds.
func normCode(c string) string {
	c = strings.TrimSpace(c)
	if len(c) == 6 && c[0] == '0' {
		return c[1:]
	}
	return c
}

// SetSlot implements printer.SlotSetter for a CFS slot: ProfileID is the
// Creality material code the printer reports (e.g. "001001"), Type the
// material name.
func (d *Driver) SetSlot(ctx context.Context, s printer.SlotSetting) error {
	d.mu.Lock()
	online, host := d.online, d.host
	d.mu.Unlock()
	if !online {
		return printer.ErrOffline
	}
	if s.Unit < 0 || s.Slot < 0 || s.Slot > 3 {
		return &printer.RejectedError{Reason: "only a CFS slot can be set"}
	}
	if _, err := modifyMaterial(s, codeName{"x", "x"}); err != nil {
		return err // bad code or colour: refused before dialling
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(wctx, fmt.Sprintf("ws://%s:%d", host, crealityWSPort), nil)
	if err != nil {
		return printer.ErrOffline
	}
	defer c.CloseNow()
	code := normCode(s.ProfileID)
	cn, ok := readCodeNames(wctx, c)[code]
	if !ok {
		cn, ok = knownCodes[code]
	}
	if !ok {
		return &printer.RejectedError{Reason: fmt.Sprintf("the printer's name for material code %s is not known: "+
			"set such a spool once on the printer screen, then the farm can set it", code)}
	}
	msg, err := modifyMaterial(s, cn)
	if err != nil {
		return err
	}
	if err := c.Write(wctx, websocket.MessageText, msg); err != nil {
		return err
	}
	d.log.Info("cfs slot set", "unit", s.Unit, "slot", s.Slot, "material", code, "vendor", cn.vendor, "name", cn.name,
		"type", s.Type, "color", s.Color)
	return c.Close(websocket.StatusNormalClosure, "")
}

// ClearSlot implements printer.SlotClearer. A CFS keeps the description of a
// spool taken out and gives it to the next one without a chip some 35 s after
// it is in; written empty, the slot shows code 0 (found live on a K2 Plus
// 2026-12-26). There is no reply, so the slots are read until it shows.
func (d *Driver) ClearSlot(ctx context.Context, unit, slot int) error {
	d.mu.Lock()
	online, host := d.online, d.host
	d.mu.Unlock()
	if !online {
		return printer.ErrOffline
	}
	if unit < 0 || slot < 0 || slot > 3 {
		return printer.ErrUnsupported
	}
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(wctx, fmt.Sprintf("ws://%s:%d", host, crealityWSPort), nil)
	if err != nil {
		return printer.ErrOffline
	}
	defer c.CloseNow()
	if err := c.Write(wctx, websocket.MessageText, emptyMaterial(unit, slot)); err != nil {
		return err
	}
	for range 4 {
		select {
		case <-wctx.Done():
			return printer.ErrNoAck
		case <-time.After(2 * time.Second):
		}
		for _, m := range readSlots(wctx, c) {
			if m.box == unit+1 && m.slot == slot && strings.Trim(m.code, "0") == "" {
				return c.Close(websocket.StatusNormalClosure, "")
			}
		}
	}
	return printer.ErrNoAck
}

func emptyMaterial(unit, slot int) []byte {
	return fmt.Appendf(nil, `{"method":"set","params":{"modifyMaterial":{"boxId":%d,"id":%d,"vendor":"","type":"","name":"",`+
		`"rfid":"","color":"","minTemp":0.0,"maxTemp":0.0,"pressure":0.0}}}`, unit+1, slot)
}

// readCodeNames returns the vendor and name of every material code a slot
// holds.
func readCodeNames(ctx context.Context, c *websocket.Conn) map[string]codeName {
	out := map[string]codeName{}
	for _, m := range readSlots(ctx, c) {
		if code := normCode(m.code); len(code) == 5 && code != "00000" && m.vendor != "" && m.name != "" {
			out[code] = codeName{m.vendor, m.name}
		}
	}
	return out
}

type cfsEntry struct {
	box, slot          int
	code, vendor, name string
}

// readSlots asks the printer for its slots (boxsInfo); empty when the answer
// does not come.
func readSlots(ctx context.Context, c *websocket.Conn) []cfsEntry {
	var out []cfsEntry
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := c.Write(rctx, websocket.MessageText, []byte(`{"method":"get","params":{"boxsInfo":1}}`)); err != nil {
		return out
	}
	for {
		_, b, err := c.Read(rctx)
		if err != nil {
			return out
		}
		if !strings.Contains(string(b), "materialBoxs") {
			continue
		}
		var msg struct {
			BoxsInfo struct {
				MaterialBoxs []struct {
					ID        int `json:"id"`
					Materials []struct {
						ID     int    `json:"id"`
						Vendor string `json:"vendor"`
						Name   string `json:"name"`
						RFID   string `json:"rfid"`
					} `json:"materials"`
				} `json:"materialBoxs"`
			} `json:"boxsInfo"`
		}
		if json.Unmarshal(b, &msg) != nil {
			return out
		}
		for _, box := range msg.BoxsInfo.MaterialBoxs {
			for _, m := range box.Materials {
				out = append(out, cfsEntry{box.ID, m.ID, m.RFID, m.Vendor, m.Name})
			}
		}
		return out
	}
}

// modifyMaterial is the message that sets a CFS slot to a material code with
// the vendor and name the printer knows the code by.
func modifyMaterial(s printer.SlotSetting, cn codeName) ([]byte, error) {
	code := normCode(s.ProfileID) // the report adds a leading 0, as to the colour
	if len(code) != 5 || strings.Trim(code, "0123456789") != "" {
		return nil, &printer.RejectedError{Reason: fmt.Sprintf("%q is not a Creality material code", s.ProfileID)}
	}
	// A CFS keeps no see-through mark: the farm does (hub.WriteSlot).
	color := strings.ToLower(strings.TrimPrefix(colorlab.Solid(s.Color), "#"))
	if len(color) != 6 {
		return nil, &printer.RejectedError{Reason: "the colour must be RRGGBB"}
	}
	material := baseMaterial(s.Type)
	lo, hi := float64(s.NozzleMin), float64(s.NozzleMax)
	if lo <= 0 || hi <= lo {
		t, ok := slotTemps[material]
		if !ok {
			t = slotTemps["PLA"]
		}
		lo, hi = t[0], t[1]
	}
	return json.Marshal(map[string]any{"method": "set", "params": map[string]any{"modifyMaterial": map[string]any{
		"boxId":    s.Unit + 1,
		"id":       s.Slot,
		"vendor":   cn.vendor,
		"type":     material,
		"name":     cn.name,
		"rfid":     code,
		"color":    "#0" + color,
		"minTemp":  json.Number(fmt.Sprintf("%.1f", lo)),
		"maxTemp":  json.Number(fmt.Sprintf("%.1f", hi)),
		"pressure": json.Number("0.04"),
	}}})
}

// baseMaterial is the material class of a filament name ("Hyper PLA" ->
// "PLA", "PETG-CF" -> "PETG"); the name itself when none is known.
func baseMaterial(name string) string {
	up := strings.ToUpper(name)
	for _, m := range []string{"PETG", "PLA", "ABS", "ASA", "TPU", "PA", "PC"} {
		for _, w := range strings.FieldsFunc(up, func(r rune) bool { return r == ' ' || r == '-' || r == '+' || r == '_' }) {
			if w == m {
				return m
			}
		}
	}
	if up == "" {
		return "PLA"
	}
	return strings.TrimSpace(name)
}
