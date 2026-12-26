package bambu

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Commands are published to device/<serial>/request with a unique sequence_id.
// The printer answers on the report topic with the same command and sequence_id
// plus "result" ("success" / "fail") and sometimes "reason".

const ackTimeout = 8 * time.Second

// amsLite is the unit id of the AMS Lite of an A2L.
const amsLite = 16

type ack struct {
	result, reason string
}

var seqCounter atomic.Uint64

func init() { seqCounter.Store(uint64(time.Now().Unix()) % 1000000 * 1000) }

// Command implements printer.Commander.
func (d *Driver) Command(ctx context.Context, a printer.Action) error {
	d.mu.Lock()
	c := d.client
	online := d.online
	serial := d.serial
	nodes := lightNodes(d.doc)
	d.mu.Unlock()
	if c == nil || !online || serial == "" {
		return printer.ErrOffline
	}

	var msgs []map[string]any
	switch a {
	case printer.ActionPause, printer.ActionResume, printer.ActionStop:
		msgs = append(msgs, map[string]any{"print": map[string]any{"command": string(a), "param": ""}})
	case printer.ActionLightOn, printer.ActionLightOff:
		mode := "on"
		if a == printer.ActionLightOff {
			mode = "off"
		}
		if len(nodes) == 0 {
			nodes = []string{"chamber_light"}
		}
		for _, n := range nodes {
			msgs = append(msgs, map[string]any{"system": map[string]any{
				"command": "ledctrl", "led_node": n, "led_mode": mode,
				"led_on_time": 500, "led_off_time": 500, "loop_times": 0, "interval_time": 0,
			}})
		}
	case printer.ActionRecordOn, printer.ActionRecordOff:
		control := "enable"
		if a == printer.ActionRecordOff {
			control = "disable"
		}
		msgs = append(msgs, map[string]any{"camera": map[string]any{"command": "ipcam_record_set", "control": control}})
	default:
		return printer.ErrUnsupported
	}

	for _, m := range msgs {
		if err := d.sendAndWait(ctx, serial, m); err != nil {
			return err
		}
	}
	return nil
}

func (d *Driver) sendAndWait(ctx context.Context, serial string, msg map[string]any) error {
	seq := strconv.FormatUint(seqCounter.Add(1), 10)
	for _, v := range msg {
		v.(map[string]any)["sequence_id"] = seq
	}
	payload, _ := json.Marshal(msg)

	ch := make(chan ack, 1)
	d.mu.Lock()
	if d.pending == nil {
		d.pending = map[string]chan ack{}
	}
	d.pending[seq] = ch
	c := d.client
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.pending, seq)
		d.mu.Unlock()
	}()
	if c == nil {
		return printer.ErrOffline
	}

	tok := c.Publish("device/"+serial+"/request", 0, false, payload)
	if !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		return printer.ErrOffline
	}
	d.log.Info("command sent", "payload", string(payload))

	select {
	case r := <-ch:
		if r.result != "" && !strings.EqualFold(r.result, "success") && !strings.EqualFold(r.result, "ok") {
			reason := r.reason
			if reason == "" {
				reason = r.result
			}
			return &printer.RejectedError{Reason: reason}
		}
		return nil
	case <-time.After(ackTimeout):
		return printer.ErrNoAck
	case <-ctx.Done():
		return ctx.Err()
	}
}

// handleAcks delivers command replies contained in a report to waiting callers.
func (d *Driver) handleAcks(delta map[string]any) {
	for _, v := range delta {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		seq, _ := getStr(m, "sequence_id")
		if seq == "" {
			continue
		}
		cmd, _ := getStr(m, "command")
		if cmd == "push_status" {
			continue
		}
		d.mu.Lock()
		ch := d.pending[seq]
		d.mu.Unlock()
		if ch == nil {
			continue
		}
		res, _ := getStr(m, "result")
		reason, _ := getStr(m, "reason")
		select {
		case ch <- ack{result: res, reason: reason}:
		default:
		}
	}
}

// SetSlot implements printer.SlotSetter: the same two commands the printer's
// screen and Bambu Studio send (the printer echoes them with "result").
func (d *Driver) SetSlot(ctx context.Context, s printer.SlotSetting) error {
	d.mu.Lock()
	c, online, serial := d.client, d.online, d.serial
	d.mu.Unlock()
	if c == nil || !online || serial == "" {
		return printer.ErrOffline
	}
	if s.Unit < 0 {
		return printer.ErrUnsupported // external spool: not tried on a real printer yet
	}
	diameter := s.NozzleDiameter
	if diameter <= 0 {
		diameter = 0.4
	}
	color := strings.ToUpper(strings.TrimPrefix(s.Color, "#"))
	if len(color) == 6 {
		color += "FF"
	}
	setting := map[string]any{"print": map[string]any{
		"command": "ams_filament_setting", "ams_id": s.Unit, "tray_id": s.Slot, "slot_id": s.Slot,
		"tray_info_idx": s.ProfileID, "tray_type": s.Type, "tray_color": color,
		"nozzle_temp_min": s.NozzleMin, "nozzle_temp_max": s.NozzleMax,
	}}
	if err := d.sendAndWait(ctx, serial, setting); err != nil {
		return err
	}
	cali := map[string]any{"print": map[string]any{
		"command": "extrusion_cali_sel", "ams_id": s.Unit, "tray_id": s.Slot, "slot_id": s.Slot,
		"filament_id": s.ProfileID, "nozzle_diameter": strconv.FormatFloat(diameter, 'f', -1, 64), "cali_idx": -1,
	}}
	return d.sendAndWait(ctx, serial, cali)
}

// ClearSlot implements printer.SlotClearer: the slot description with nothing in
// it. An AMS 2 Pro answers "fail" for an empty slot, whatever the description.
func (d *Driver) ClearSlot(ctx context.Context, unit, slot int) error {
	d.mu.Lock()
	c, online, serial := d.client, d.online, d.serial
	d.mu.Unlock()
	if c == nil || !online || serial == "" {
		return printer.ErrOffline
	}
	if unit < 0 {
		return printer.ErrUnsupported
	}
	return d.sendAndWait(ctx, serial, map[string]any{"print": map[string]any{
		"command": "ams_filament_setting", "ams_id": unit, "tray_id": slot, "slot_id": slot,
		"tray_info_idx": "", "tray_type": "", "tray_color": "FFFFFFFF",
		"nozzle_temp_min": 0, "nozzle_temp_max": 0,
	}})
}

// ReadChip implements printer.ChipReader: the command Bambu Studio sends for
// "refresh" of a slot. An AMS 2 Pro answers at once, turns the spool, has the
// tag after about 20 s and the rest of the spool some 15 s later.
func (d *Driver) ReadChip(ctx context.Context, unit, slot int) error {
	d.mu.Lock()
	c, online, serial := d.client, d.online, d.serial
	d.mu.Unlock()
	if c == nil || !online || serial == "" {
		return printer.ErrOffline
	}
	if unit < 0 {
		return printer.ErrUnsupported
	}
	return d.sendAndWait(ctx, serial, map[string]any{"print": map[string]any{
		"command": "ams_get_rfid", "ams_id": unit, "slot_id": slot, "mode": 0,
	}})
}

// ReadsAtStart: the AMS Lite of an A2L (unit 16) knows a spool swapped while
// the printer was off; an AMS 2 Pro does not.
func (d *Driver) ReadsAtStart(unit int) bool { return unit == amsLite }
