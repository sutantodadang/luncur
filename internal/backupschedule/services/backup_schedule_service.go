// Package services contains scheduled backup tick and loop orchestration.
package services

import (
	"context"
	"log"
	"time"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
)

// Backup is the subset of backup operations the schedule drives.
type Backup interface {
	ScheduledDue(ctx context.Context) (bool, error)
	Create(ctx context.Context, upload bool) (repositories.Backup, []string, error)
	Prune(ctx context.Context) (int, error)
}

// Notification is the event payload emitted when a scheduled backup fails.
type Notification struct {
	Event   string
	Project string
	App     string
	Err     string
}

// Ticker is the cancellation-aware tick source the loop waits on.
type Ticker interface {
	Chan() <-chan time.Time
	Stop()
}

// Clock creates the loop ticker; tests substitute a manual ticker.
type Clock interface {
	NewTicker(d time.Duration) Ticker
}

type realClock struct{}

func (realClock) NewTicker(d time.Duration) Ticker { return realTicker{t: time.NewTicker(d)} }

type realTicker struct{ t *time.Ticker }

func (r realTicker) Chan() <-chan time.Time { return r.t.C }
func (r realTicker) Stop()                  { r.t.Stop() }

type Dependencies struct {
	Backup   Backup
	Notify   func(Notification)
	Logf     func(format string, args ...any)
	Clock    Clock
	Interval time.Duration
}

type Service interface {
	RunOnce(ctx context.Context)
	Run(ctx context.Context)
}

type BackupScheduleService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *BackupScheduleService {
	if deps.Clock == nil {
		deps.Clock = realClock{}
	}
	if deps.Logf == nil {
		deps.Logf = log.Printf
	}
	if deps.Notify == nil {
		deps.Notify = func(Notification) {}
	}
	if deps.Interval <= 0 {
		deps.Interval = time.Hour
	}
	return &BackupScheduleService{deps: deps}
}

// RunOnce performs one scheduled-backup tick.
func (s *BackupScheduleService) RunOnce(ctx context.Context) {
	if s.deps.Backup == nil {
		return
	}
	due, err := s.deps.Backup.ScheduledDue(ctx)
	if err != nil {
		s.deps.Logf("backup schedule: %v", err)
		return
	}
	if !due {
		return
	}
	if _, warnings, err := s.deps.Backup.Create(ctx, true); err != nil {
		s.deps.Logf("scheduled backup: %v", err)
		s.deps.Notify(Notification{Event: "backup_failed", Project: "system", App: "backup", Err: err.Error()})
	} else if len(warnings) > 0 {
		s.deps.Logf("scheduled backup warnings: %v", warnings)
	}
	if _, err := s.deps.Backup.Prune(ctx); err != nil {
		s.deps.Logf("scheduled prune: %v", err)
	}
}

// Run runs the scheduled-backup loop until ctx ends.
func (s *BackupScheduleService) Run(ctx context.Context) {
	tick := s.deps.Clock.NewTicker(s.deps.Interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.Chan():
			s.RunOnce(ctx)
		}
	}
}
