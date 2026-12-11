// Package backup makes scheduled copies of the farm database into
// <data folder>/backups and keeps the newest few of them.
package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Settings keys in the store's settings table.
const (
	keyEnabled = "backup_enabled"
	keyTime    = "backup_time"
	keyKeep    = "backup_keep"
)

// Defaults: every day at 03:00, the last 14 copies.
const (
	DefaultTime = "03:00"
	DefaultKeep = 14
	MaxKeep     = 365
)

// stampLayout names copies farm-20261202-030000.db, so names sort by time.
const stampLayout = "20060102-150405"

var copyName = regexp.MustCompile(`^farm-\d{8}-\d{6}\.db$`)

// Store is what the manager needs from the database.
type Store interface {
	BackupTo(ctx context.Context, path string) error
	Setting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Settings say when to back up and how many copies to keep.
type Settings struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"` // HH:MM, server local time
	Keep    int    `json:"keep"`
}

// Validate checks the settings and normalizes the time to HH:MM.
func (s *Settings) Validate() error {
	h, m, err := parseClock(s.Time)
	if err != nil {
		return err
	}
	s.Time = fmt.Sprintf("%02d:%02d", h, m)
	if s.Keep < 1 || s.Keep > MaxKeep {
		return fmt.Errorf("copies to keep must be from 1 to %d", MaxKeep)
	}
	return nil
}

func parseClock(v string) (int, int, error) {
	hs, ms, ok := strings.Cut(strings.TrimSpace(v), ":")
	h, err1 := strconv.Atoi(hs)
	m, err2 := strconv.Atoi(ms)
	if !ok || err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("time must be HH:MM, got %q", v)
	}
	return h, m, nil
}

// Copy is one backup file.
type Copy struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

// Result is the outcome of the last backup attempt.
type Result struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Name  string    `json:"name,omitempty"`
	Error string    `json:"error,omitempty"`
}

// Status is what the settings page shows.
type Status struct {
	Settings
	Dir    string    `json:"dir"`
	NextAt time.Time `json:"next_at,omitempty"`
	Last   *Result   `json:"last,omitempty"`
	Copies []Copy    `json:"copies"`
}

// Manager runs the backups.
type Manager struct {
	log   *slog.Logger
	store Store
	dir   string
	now   func() time.Time

	run    sync.Mutex // one backup at a time
	mu     sync.Mutex
	last   *Result
	nextAt time.Time
	wake   chan struct{}
}

// New creates a manager writing copies into dir.
func New(log *slog.Logger, st Store, dir string) *Manager {
	return &Manager{log: log, store: st, dir: dir, now: time.Now, wake: make(chan struct{}, 1)}
}

// Settings returns the stored settings, defaults where not set.
func (m *Manager) Settings(ctx context.Context) (Settings, error) {
	s := Settings{Enabled: true, Time: DefaultTime, Keep: DefaultKeep}
	v, err := m.store.Setting(ctx, keyEnabled)
	if err != nil {
		return s, err
	}
	if v != "" {
		s.Enabled = v == "1"
	}
	if v, _ := m.store.Setting(ctx, keyTime); v != "" {
		if _, _, err := parseClock(v); err == nil {
			s.Time = v
		}
	}
	if v, _ := m.store.Setting(ctx, keyKeep); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= MaxKeep {
			s.Keep = n
		}
	}
	return s, nil
}

// SaveSettings validates and stores the settings; the schedule follows at once.
func (m *Manager) SaveSettings(ctx context.Context, s Settings) (Settings, error) {
	if err := s.Validate(); err != nil {
		return s, err
	}
	enabled := "0"
	if s.Enabled {
		enabled = "1"
	}
	for k, v := range map[string]string{keyEnabled: enabled, keyTime: s.Time, keyKeep: strconv.Itoa(s.Keep)} {
		if err := m.store.SetSetting(ctx, k, v); err != nil {
			return s, err
		}
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return s, nil
}

// Status reports settings, schedule, last result and the copies on disk.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	s, err := m.Settings(ctx)
	if err != nil {
		return Status{}, err
	}
	copies, err := m.List()
	if err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{Settings: s, Dir: m.dir, Last: m.last, Copies: copies}
	if s.Enabled {
		st.NextAt = m.nextAt
	}
	return st, nil
}

// List returns the copies in the folder, newest first.
func (m *Manager) List() ([]Copy, error) {
	entries, err := os.ReadDir(m.dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Copy{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Copy{}
	for _, e := range entries {
		if e.IsDir() || !copyName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		c := Copy{Name: e.Name(), Size: info.Size(), Created: info.ModTime()}
		if t, err := time.ParseInLocation(stampLayout, strings.TrimSuffix(strings.TrimPrefix(e.Name(), "farm-"), ".db"), time.Local); err == nil {
			c.Created = t
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// BackupNow writes a new copy and then removes the copies over the limit.
func (m *Manager) BackupNow(ctx context.Context) (Copy, error) {
	m.run.Lock()
	defer m.run.Unlock()
	c, err := m.backup(ctx)
	res := &Result{At: m.now(), OK: err == nil, Name: c.Name}
	if err != nil {
		res.Error = err.Error()
		m.log.Error("database backup failed", "err", err)
	} else {
		m.log.Info("database backup", "file", filepath.Join(m.dir, c.Name), "bytes", c.Size)
	}
	m.mu.Lock()
	m.last = res
	m.mu.Unlock()
	if err != nil {
		return c, err
	}
	s, serr := m.Settings(ctx)
	if serr != nil {
		return c, nil
	}
	if err := m.rotate(s.Keep); err != nil {
		m.log.Warn("backup rotation", "err", err)
	}
	return c, nil
}

func (m *Manager) backup(ctx context.Context) (Copy, error) {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return Copy{}, err
	}
	now := m.now()
	name := "farm-" + now.Format(stampLayout) + ".db"
	final := filepath.Join(m.dir, name)
	if _, err := os.Stat(final); err == nil {
		return Copy{}, fmt.Errorf("%s already exists", name)
	}
	tmp := final + ".tmp"
	_ = os.Remove(tmp)
	if err := m.store.BackupTo(ctx, tmp); err != nil {
		_ = os.Remove(tmp)
		return Copy{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return Copy{}, err
	}
	info, err := os.Stat(final)
	if err != nil {
		return Copy{}, err
	}
	return Copy{Name: name, Size: info.Size(), Created: now}, nil
}

// rotate keeps the newest keep copies. Only files named like copies are
// touched, plus copies left half-written (.tmp) by an earlier run.
func (m *Manager) rotate(keep int) error {
	copies, err := m.List()
	if err != nil {
		return err
	}
	var errs []error
	for i := keep; i < len(copies); i++ {
		if err := os.Remove(filepath.Join(m.dir, copies[i].Name)); err != nil {
			errs = append(errs, err)
		} else {
			m.log.Info("old database backup removed", "file", copies[i].Name)
		}
	}
	entries, _ := os.ReadDir(m.dir)
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".tmp") || !copyName.MatchString(strings.TrimSuffix(n, ".tmp")) {
			continue
		}
		if info, err := e.Info(); err == nil && m.now().Sub(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(m.dir, n))
		}
	}
	return errors.Join(errs...)
}

// NextRun returns the first moment at the clock time hh:mm after now.
func NextRun(now time.Time, clock string) time.Time {
	h, mi, err := parseClock(clock)
	if err != nil {
		h, mi, _ = parseClock(DefaultTime)
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, mi, 0, 0, now.Location())
	if !t.After(now) {
		t = time.Date(now.Year(), now.Month(), now.Day()+1, h, mi, 0, 0, now.Location())
	}
	return t
}

// Run backs up once at start when the newest copy is older than a day, then
// every day at the set time, until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	if s, err := m.Settings(ctx); err == nil && s.Enabled {
		copies, _ := m.List()
		if len(copies) == 0 || m.now().Sub(copies[0].Created) > 24*time.Hour {
			_, _ = m.BackupNow(ctx)
		}
	}
	for {
		s, err := m.Settings(ctx)
		if err != nil {
			m.log.Error("backup settings", "err", err)
			s = Settings{Enabled: true, Time: DefaultTime, Keep: DefaultKeep}
		}
		next := NextRun(m.now(), s.Time)
		m.mu.Lock()
		m.nextAt = next
		m.mu.Unlock()
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.wake:
			timer.Stop()
			continue
		case <-timer.C:
		}
		if s, err := m.Settings(ctx); err == nil && s.Enabled {
			_, _ = m.BackupNow(ctx)
		}
	}
}
