package camera

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// The camera of a Bambu A/P series printer (port 6000) takes one connection at
// a time. So the farm keeps a single reader per printer and hands every frame
// to all who watch (live views, snapshots); the newest frame also answers
// snapshots at once while the reader runs.

// feedLinger keeps a reader running for a while after the last watcher, so a
// camera wall taking snapshots in turn does not reconnect every time.
var feedLinger = 20 * time.Second

// frameFresh is how old the newest frame may be to answer a snapshot.
const frameFresh = 3 * time.Second

type feed struct {
	subs   map[chan []byte]struct{}
	last   []byte
	lastAt time.Time
	err    error
	done   chan struct{}
	stop   context.CancelFunc
	idle   *time.Timer
}

// watch subscribes to the frames of a printer's port 6000 camera, starting
// the reader when there is none. The channel is closed when the reader stops;
// leave() ends the subscription.
func (m *Manager) watch(cfg printer.Config) (ch chan []byte, f *feed, leave func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f = m.feeds[cfg.ID]
	if f == nil {
		ctx, cancel := context.WithCancel(context.Background())
		f = &feed{subs: map[chan []byte]struct{}{}, done: make(chan struct{}), stop: cancel}
		m.feeds[cfg.ID] = f
		go m.runFeed(ctx, cfg, f)
	}
	if f.idle != nil {
		f.idle.Stop()
		f.idle = nil
	}
	ch = make(chan []byte, 1)
	f.subs[ch] = struct{}{}
	once := sync.Once{}
	leave = func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if _, ok := f.subs[ch]; !ok {
				return
			}
			delete(f.subs, ch)
			if len(f.subs) == 0 && f.idle == nil {
				f.idle = time.AfterFunc(feedLinger, func() {
					m.mu.Lock()
					defer m.mu.Unlock()
					if len(f.subs) == 0 {
						f.stop()
					}
				})
			}
		})
	}
	return ch, f, leave
}

func (m *Manager) runFeed(ctx context.Context, cfg printer.Config, f *feed) {
	m.log.Info("camera reader started", "printer", cfg.ID)
	err := readJPEGStream(ctx, cfg, func(frame []byte) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		f.last, f.lastAt = frame, time.Now()
		for ch := range f.subs {
			select {
			case <-ch: // drop a frame nobody took yet
			default:
			}
			ch <- frame
		}
		return true
	})
	if err == nil {
		err = errors.New("camera: the reader stopped")
	}
	m.mu.Lock()
	f.err = err
	if m.feeds[cfg.ID] == f {
		delete(m.feeds, cfg.ID)
	}
	for ch := range f.subs {
		close(ch)
	}
	f.subs = map[chan []byte]struct{}{}
	m.mu.Unlock()
	close(f.done)
	f.stop()
	m.log.Info("camera reader stopped", "printer", cfg.ID, "err", err)
}

// feedErr is why a reader stopped.
func (m *Manager) feedErr(f *feed) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.err != nil && !errors.Is(f.err, context.Canceled) {
		return f.err
	}
	return errors.New("camera: the picture stopped")
}

// feedSnapshot returns the newest frame of a port 6000 camera, or waits for the next one.
func (m *Manager) feedSnapshot(ctx context.Context, cfg printer.Config) ([]byte, error) {
	ch, f, leave := m.watch(cfg)
	defer leave()
	m.mu.Lock()
	if len(f.last) > 0 && time.Since(f.lastAt) < frameFresh {
		frame := f.last
		m.mu.Unlock()
		return frame, nil
	}
	m.mu.Unlock()
	select {
	case frame, ok := <-ch:
		if !ok {
			return nil, m.feedErr(f)
		}
		return frame, nil
	case <-ctx.Done():
		return nil, errors.New("camera: no picture in time")
	}
}

// feedLive writes the frames of a port 6000 camera as MJPEG until ctx ends.
// Nothing is written before the first frame, so a failure can still be answered.
func (m *Manager) feedLive(ctx context.Context, cfg printer.Config, w http.ResponseWriter) error {
	ch, f, leave := m.watch(cfg)
	defer leave()
	var mw *mjpeg
	first := time.NewTimer(25 * time.Second)
	defer first.Stop()
	for {
		select {
		case frame, ok := <-ch:
			if !ok {
				if mw == nil {
					return m.feedErr(f)
				}
				return nil
			}
			if mw == nil {
				mw = newMJPEG(w)
			}
			if err := mw.frame(frame); err != nil {
				return nil // the viewer went away
			}
		case <-first.C:
			if mw == nil {
				return errors.New("camera: no picture in time")
			}
		case <-ctx.Done():
			return nil
		}
	}
}
