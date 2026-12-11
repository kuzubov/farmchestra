// Package power stops the farm softly: no new long work is taken, the work
// under way (prints being sent, slicing, videos and files being moved,
// uploads) is waited for, the database is backed up, then the server stops
// and restarts itself, or Windows restarts or shuts down.
//
// Long work anywhere in the server registers itself with Begin, so the stop
// knows what it waits for.
package power

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sort"
	"sync"
	"time"
)

// Action is what happens after the farm has stopped.
type Action string

const (
	RestartServer Action = "restart_server" // the farm server starts again
	RestartPC     Action = "restart_pc"     // Windows restarts (the tray starts the farm at sign-in)
	ShutdownPC    Action = "shutdown_pc"    // Windows shuts down
	StopServer    Action = "stop_server"    // the server stops (the tray's Stop)
)

func (a Action) valid() bool {
	switch a {
	case RestartServer, RestartPC, ShutdownPC, StopServer:
		return true
	}
	return false
}

// ErrStopping refuses new long work while the farm is stopping.
var ErrStopping = errors.New("the farm is shutting down: no new work is started")

// Activity is long work under way.
type Activity struct {
	ID    int64     `json:"id"`
	What  string    `json:"what"`
	Since time.Time `json:"since"`
}

var (
	mu       sync.Mutex
	acts     = map[int64]Activity{}
	nextID   int64
	stopping bool
)

// Begin registers long work; call the returned func when it has ended.
func Begin(what string) (done func()) {
	mu.Lock()
	nextID++
	id := nextID
	acts[id] = Activity{ID: id, What: what, Since: time.Now()}
	mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			mu.Lock()
			delete(acts, id)
			mu.Unlock()
		})
	}
}

// Busy lists the work under way, oldest first.
func Busy() []Activity {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Activity, 0, len(acts))
	for _, a := range acts {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Stopping reports whether the farm is stopping: long work that can wait
// for the next start (a new print to send, slicing) is not started.
func Stopping() bool {
	mu.Lock()
	defer mu.Unlock()
	return stopping
}

func setStopping(v bool) {
	mu.Lock()
	stopping = v
	mu.Unlock()
}

// Phase of a stop.
const (
	PhaseWaiting  = "waiting"  // for the work under way
	PhaseBackup   = "backup"   // copying the database
	PhaseStopping = "stopping" // the server is closing
)

// Status is what the web page shows.
type Status struct {
	Stopping  bool       `json:"stopping"`
	Action    Action     `json:"action,omitempty"`
	Phase     string     `json:"phase,omitempty"`
	Since     time.Time  `json:"since,omitzero"`
	Force     bool       `json:"force,omitempty"`
	Busy      []Activity `json:"busy"`
	BackupErr string     `json:"backup_error,omitempty"`
	// Supported: actions this computer can do (Windows restart and shutdown
	// only on Windows).
	Supported []Action `json:"supported"`
}

// Manager runs one stop at a time.
type Manager struct {
	log    *slog.Logger
	backup func(ctx context.Context) error // nil: no backup
	stop   func(Action)                    // stops the server; main does the action after

	mu       sync.Mutex
	action   Action
	phase    string
	since    time.Time
	force    bool
	cancel   chan struct{}
	backupEr string
}

// New makes a manager. stop is called once everything is done: it must end
// the server, which then does the action.
func New(log *slog.Logger, backup func(ctx context.Context) error, stop func(Action)) *Manager {
	return &Manager{log: log, backup: backup, stop: stop}
}

// Supported are the actions possible on this computer.
func Supported() []Action {
	if runtime.GOOS == "windows" {
		return []Action{RestartServer, RestartPC, ShutdownPC}
	}
	return []Action{RestartServer}
}

func supported(a Action) bool {
	if a == StopServer {
		return true
	}
	for _, s := range Supported() {
		if s == a {
			return true
		}
	}
	return false
}

// Status reports the stop under way, if any, and the work under way.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{Stopping: m.action != "", Action: m.action, Phase: m.phase, Since: m.since, Force: m.force,
		Busy: Busy(), BackupErr: m.backupEr, Supported: Supported()}
}

// Request starts a soft stop. A second request while one runs may change the
// action or set force (stop without waiting for the work under way).
func (m *Manager) Request(a Action, force bool) error {
	if !a.valid() {
		return fmt.Errorf("unknown action %q", a)
	}
	if !supported(a) {
		return fmt.Errorf("%s is not possible on this computer", a)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.action != "" {
		if m.phase != PhaseWaiting {
			return errors.New("the farm is already stopping")
		}
		m.action, m.force = a, m.force || force
		m.log.Info("farm stop changed", "action", a, "force", m.force)
		return nil
	}
	m.action, m.phase, m.since, m.force, m.backupEr = a, PhaseWaiting, time.Now(), force, ""
	m.cancel = make(chan struct{})
	setStopping(true)
	m.log.Info("farm stop asked", "action", a, "force", force, "busy", len(Busy()))
	go m.run(m.cancel)
	return nil
}

// Cancel stops waiting: the farm goes on working. Not possible once the
// backup has begun.
func (m *Manager) Cancel() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.action == "" {
		return nil
	}
	if m.phase != PhaseWaiting {
		return errors.New("too late: the farm is already stopping")
	}
	close(m.cancel)
	m.action, m.phase, m.force = "", "", false
	setStopping(false)
	m.log.Info("farm stop cancelled")
	return nil
}

// poll is how often the work under way is checked.
var poll = 500 * time.Millisecond

func (m *Manager) run(cancel chan struct{}) {
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		m.mu.Lock()
		force := m.force
		m.mu.Unlock()
		if force || len(Busy()) == 0 {
			break
		}
		select {
		case <-cancel:
			return
		case <-t.C:
		}
	}
	m.mu.Lock()
	select {
	case <-cancel:
		m.mu.Unlock()
		return
	default:
	}
	if left := Busy(); len(left) > 0 {
		m.log.Warn("farm stops without waiting", "busy", len(left))
	}
	m.phase = PhaseBackup
	m.mu.Unlock()

	if m.backup != nil {
		ctx, done := context.WithTimeout(context.Background(), 2*time.Minute)
		err := m.backup(ctx)
		done()
		if err != nil {
			m.log.Error("backup before the stop failed", "err", err)
			m.mu.Lock()
			m.backupEr = err.Error()
			m.mu.Unlock()
		}
	}

	m.mu.Lock()
	m.phase = PhaseStopping
	action := m.action
	m.mu.Unlock()
	m.log.Info("farm stopping", "action", action)
	m.stop(action)
}
