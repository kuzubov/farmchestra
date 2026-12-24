package operator

import (
	"context"
	"errors"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// A print that a printer stopped because a spool ran out goes on by itself
// when a new spool is in the same slot. Only for printers that say which slot
// ran out and that they stopped for it (Status.Runout, Creality CFS): a pause
// made by a person or for another error is never ended by the farm.
const (
	resumeTick = 2 * time.Second
	// resumeWait: the person takes the hands off, the CFS takes the filament in.
	resumeWait = 15 * time.Second
	// resumeLimit: a K2 needs about 2 minutes from the command to printing.
	resumeLimit = 5 * time.Minute
)

// States of Auto.
const (
	AutoWait     = "wait"     // no spool in the slot yet
	AutoSoon     = "soon"     // the spool is in, the farm resumes in a moment
	AutoResuming = "resuming" // the printer heats and feeds the filament
	AutoFailed   = "failed"   // it did not work, a person has to look
)

// Auto is how far the farm is with resuming a print itself.
type Auto struct {
	State string `json:"state"`
	Note  string `json:"note,omitempty"` // why it failed
}

// autoResume is one stop for a runout. The farm tries once.
type autoResume struct {
	at     time.Time // of the runout
	in     time.Time // since when the spool is in the slot, zero = empty
	sent   time.Time // the command was sent
	faults int       // errors of the printer until then
	byHand bool      // a person resumed it
	failed string
}

// autoResume looks at every printer; called every resumeTick.
func (s *Service) autoResume(ctx context.Context, now time.Time) {
	for _, st := range s.hub.Snapshot() {
		if s.resumeStep(st, now) {
			go s.resume(ctx, st)
		}
	}
}

// resumeStep brings the record of one printer up to date and reports whether
// the print is to be resumed now.
func (s *Service) resumeStep(st printer.Status, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.resumes[st.ID]
	if !st.Online {
		if r != nil {
			r.in = time.Time{} // not seen: the wait starts again
		}
		return false
	}
	if st.State != printer.StatePaused || st.Runout == nil || !st.Runout.Stopped {
		if r != nil {
			delete(s.resumes, st.ID)
			if !r.sent.IsZero() && st.State == printer.StatePrinting {
				s.log.Info("operator: print goes on after the runout", "printer", st.ID, "after", now.Sub(r.sent).Round(time.Second))
			}
		}
		return false
	}
	if r == nil || !r.at.Equal(st.Runout.At) {
		r = &autoResume{at: st.Runout.At}
		s.resumes[st.ID] = r
	}
	fail := func(why string) {
		r.failed = why
		s.log.Warn("operator: print not resumed after the runout", "printer", st.ID, "why", why)
	}
	tr, ok := tray(st, slotRef{unit: st.Runout.Unit, slot: st.Runout.Slot})
	in := ok && !tr.Empty
	switch {
	case r.failed != "":
	case !r.sent.IsZero():
		switch {
		case st.Runout.Faults > r.faults:
			fail("the printer reported an error again")
		case now.Sub(r.sent) > resumeLimit:
			fail("the print did not go on within 5 minutes")
		}
	case st.Resuming:
		r.byHand = true
	case r.byHand:
		// A person resumed it and it stopped again: theirs to look at.
	case !in:
		r.in = time.Time{}
	case r.in.IsZero():
		r.in = now
	case now.Sub(r.in) >= resumeWait && !tr.Reading:
		r.sent, r.faults = now, st.Runout.Faults
		return true
	}
	return false
}

func (s *Service) resume(ctx context.Context, st printer.Status) {
	err := printer.ErrUnsupported
	if d, ok := s.drivers.Driver(st.ID); ok {
		if c, ok := d.(printer.Commander); ok {
			err = c.Command(ctx, printer.ActionResume)
		}
	}
	if errors.Is(err, printer.ErrNoAck) {
		err = nil // the printer answers when it prints again
	}
	s.log.Info("operator: resume after the runout", "printer", st.ID, "err", err)
	if err == nil {
		return
	}
	s.mu.Lock()
	if r := s.resumes[st.ID]; r != nil && r.at.Equal(st.Runout.At) && r.failed == "" {
		r.failed = err.Error()
	}
	s.mu.Unlock()
}

// autoState is what the operator page says about it, nil when the farm does
// not resume this print.
func (s *Service) autoState(st printer.Status) *Auto {
	if st.Resuming {
		return &Auto{State: AutoResuming}
	}
	if st.Runout == nil || !st.Runout.Stopped {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.resumes[st.ID]
	switch {
	case r == nil || !r.at.Equal(st.Runout.At):
		return &Auto{State: AutoWait}
	case r.failed != "":
		return &Auto{State: AutoFailed, Note: r.failed}
	case !r.sent.IsZero():
		return &Auto{State: AutoResuming}
	case r.byHand:
		return &Auto{State: AutoFailed, Note: "the print stopped again"}
	case !r.in.IsZero():
		return &Auto{State: AutoSoon}
	}
	return &Auto{State: AutoWait}
}
