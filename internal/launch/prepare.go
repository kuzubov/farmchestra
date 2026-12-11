package launch

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/store"
)

// Prepared is a print sliced, checked and drawn, waiting for a person to
// confirm it (Sender.Commit) or not (Sender.Discard).
type Prepared struct {
	ID      string    `json:"id"`
	Result  Result    `json:"result"`
	Picture []byte    `json:"-"` // PNG: the sliced print in the colours of the spools it takes
	Expires time.Time `json:"expires"`

	printerID  string
	p          *store.Project
	f          store.ProjectFile
	plate      int // the plate asked for
	opt        Options
	checked    []*printer.TrayRef // slots of the check before slicing
	work, full string
	out        projects.Output
	st         printer.Status
	l          printer.Launcher
	onDrop     func()
	timer      *time.Timer
}

// confirmFor is how long a prepared print waits for its confirmation.
const confirmFor = 10 * time.Minute

// confirmSize is the size of the picture shown for the confirmation (and kept
// with the job).
const confirmSize = 720

// ErrNoPrepared: the prepared print is gone (confirmed or discarded already,
// or not confirmed in time).
var ErrNoPrepared = errors.New("the sliced print is no longer waiting (not confirmed in time?): start it again")

// Picture is the picture of a prepared print (nil when there is none or the
// print no longer waits).
func (s *Sender) Picture(id string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pr := s.prepared[id]; pr != nil {
		return pr.Picture
	}
	return nil
}

// Discard drops a prepared print: nothing is sent, the printer is free again.
func (s *Sender) Discard(id string) bool { return s.drop(id, "discarded") }

func (s *Sender) drop(id, why string) bool {
	s.mu.Lock()
	pr := s.prepared[id]
	delete(s.prepared, id)
	if pr != nil {
		pr.timer.Stop()
	}
	s.mu.Unlock()
	if pr == nil {
		return false
	}
	os.RemoveAll(pr.work)
	s.free(pr.printerID)
	s.log.Info("prepared print dropped", "id", id, "printer", pr.printerID, "file", pr.f.Path, "why", why)
	if pr.onDrop != nil {
		pr.onDrop()
	}
	return true
}

// free lets other prints go to the printer again.
func (s *Sender) free(printerID string) {
	s.mu.Lock()
	delete(s.busy, printerID)
	s.mu.Unlock()
}

// sameSlots tells whether two filament to slot mappings are the same.
func sameSlots(a, b []*printer.TrayRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if (a[i] == nil) != (b[i] == nil) || (a[i] != nil && *a[i] != *b[i]) {
			return false
		}
	}
	return true
}

func newPrepID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
