package datadir

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// Status is what the settings page shows about the data folder.
type Status struct {
	Layout
	// MediaOverride is set when the config file keeps the videos outside the root.
	MediaOverride string      `json:"media_override,omitempty"`
	ConfigPath    string      `json:"config_path"`
	FreeBytes     uint64      `json:"free_bytes"`
	Parts         []Part      `json:"parts"`
	Moving        string      `json:"moving,omitempty"` // target of a move that is about to start
	LastMove      *MoveResult `json:"last_move,omitempty"`
}

// Control lets the web UI see the data folder and ask for a move. The move
// itself runs in main after the server has stopped and closed the database.
type Control struct {
	Layout        Layout
	MediaOverride string
	ConfigPath    string
	LastMove      *MoveResult

	mu      sync.Mutex
	moving  string
	request func(target string)
}

// NewControl creates the control; request is called once with the checked
// target folder and must make the server stop, move and restart.
func NewControl(l Layout, mediaOverride, configPath string, last *MoveResult, request func(string)) *Control {
	return &Control{Layout: l, MediaOverride: mediaOverride, ConfigPath: configPath, LastMove: last, request: request}
}

// Status reports the folder, its usage and the free disk space.
func (c *Control) Status() Status {
	c.mu.Lock()
	moving := c.moving
	c.mu.Unlock()
	return Status{Layout: c.Layout, MediaOverride: c.MediaOverride, ConfigPath: c.ConfigPath,
		FreeBytes: FreeBytes(c.Layout.Root), Parts: c.Layout.Usage(), Moving: moving, LastMove: c.LastMove}
}

// CheckMove validates a target folder without moving anything.
func (c *Control) CheckMove(target string) (string, error) {
	return CheckTarget(c.Layout.Root, target)
}

// RequestMove validates the target and schedules the move. The server stops
// shortly after (so the HTTP answer still reaches the browser), moves the
// folder and starts again from the new place.
func (c *Control) RequestMove(target string) (string, error) {
	t, err := CheckTarget(c.Layout.Root, target)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.moving != "" {
		return "", errors.New("a move is already in progress")
	}
	c.moving = t
	go func() {
		time.Sleep(500 * time.Millisecond)
		c.request(t)
	}()
	return t, nil
}

// SaveResult writes the outcome of a move for the next server start.
func SaveResult(path string, r MoveResult) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// TakeResult reads and removes the outcome saved by SaveResult (nil if none).
func TakeResult(path string) *MoveResult {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	_ = os.Remove(path)
	var r MoveResult
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}
