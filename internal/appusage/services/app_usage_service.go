// Package services contains per-app resource usage windowing and pruning logic.
package services

import (
	"context"
	"time"

	"github.com/sutantodadang/luncur/internal/appusage/repositories"
)

// hourLayout is the UTC hour key used by app_usage_hourly rows.
const hourLayout = "2006-01-02T15"

// retentionDays is how long hourly aggregates are kept.
const retentionDays = 30

type Service struct {
	repo repositories.Repository
	now  func() time.Time
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

// UpsertHour stores (or replaces) an app's aggregate for an hour and prunes
// aggregates older than 30 days.
func (s *Service) UpsertHour(ctx context.Context, appID int64, u repositories.UsageHour) error {
	if err := s.repo.UpsertHour(ctx, appID, u); err != nil {
		return err
	}
	cutoff := s.now().UTC().AddDate(0, 0, -retentionDays).Format(hourLayout)
	return s.repo.DeleteBefore(ctx, cutoff)
}

// Summary summarizes an app's hourly aggregates since `since`.
func (s *Service) Summary(ctx context.Context, appID int64, since time.Time) (repositories.UsageSummary, error) {
	return s.repo.SummarySince(ctx, appID, since.UTC().Format(hourLayout))
}
