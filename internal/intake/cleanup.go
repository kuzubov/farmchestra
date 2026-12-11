package intake

import (
	"context"
	"strconv"
	"time"

	"github.com/kuzubov/farmchestra/internal/store"
)

// KeepDaysKey is the setting: how many days a one-off product is kept after
// its last task was printed (or, without tasks, after it last changed).
const KeepDaysKey = "oneoff_keep_days"

// DefaultKeepDays is used when the setting is not stored.
const DefaultKeepDays = 14

// KeepDays returns the setting.
func (s *Service) KeepDays(ctx context.Context) int {
	v, _ := s.store.Setting(ctx, KeepDaysKey)
	if n, err := strconv.Atoi(v); err == nil && n >= 1 {
		return n
	}
	return DefaultKeepDays
}

// SetKeepDays stores the setting (1 to 365 days).
func (s *Service) SetKeepDays(ctx context.Context, days int) error {
	if days < 1 || days > 365 {
		return fail(CodeBadRequest, "keep days must be 1 to 365")
	}
	return s.store.SetSetting(ctx, KeepDaysKey, strconv.Itoa(days))
}

// RunCleanup deletes printed one-off products every hour until ctx ends.
func (s *Service) RunCleanup(ctx context.Context) {
	first := time.After(time.Minute) // after the start, then every hour
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first:
		case <-t.C:
		}
		s.Cleanup(ctx, time.Now())
	}
}

// Cleanup deletes the one-off products with no open task whose last activity
// is older than the setting. Returns how many were deleted.
func (s *Service) Cleanup(ctx context.Context, now time.Time) int {
	list, err := s.store.ListProjects(ctx)
	if err != nil {
		s.log.Error("one-off cleanup", "err", err)
		return 0
	}
	keep := time.Duration(s.KeepDays(ctx)) * 24 * time.Hour
	deleted := 0
	for _, p := range list {
		if p.Kind != store.ProjectOneOff {
			continue
		}
		open, last, err := s.store.ProjectTaskActivity(ctx, p.ID)
		if err != nil || open > 0 {
			continue
		}
		if p.UpdatedAt.After(last) {
			last = p.UpdatedAt
		}
		if now.Sub(last) < keep {
			continue
		}
		if err := s.projects.Delete(ctx, p.ID, store.DeletedOneOff); err != nil {
			s.log.Warn("one-off cleanup", "project", p.Code, "err", err)
			continue
		}
		deleted++
		s.log.Info("one-off product deleted", "project", p.Code, "name", p.Name, "last_activity", last)
	}
	return deleted
}
