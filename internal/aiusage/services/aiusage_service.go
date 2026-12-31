// Package services contains AI usage reporting and day-window logic.
package services

import (
	"context"
	"time"

	"github.com/sutantodadang/luncur/internal/aiusage/repositories"
)

// Day formats t as the UTC day key used by ai_usage rows.
func Day(t time.Time) string { return t.UTC().Format("2006-01-02") }

type Service struct {
	repo repositories.Repository
	now  func() time.Time
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

// AddUsage records one assistant request's token usage under today's UTC day.
func (s *Service) AddUsage(ctx context.Context, userID int64, workflow string, inputTokens, outputTokens int64) error {
	return s.repo.AddUsage(ctx, Day(s.now()), userID, workflow, inputTokens, outputTokens)
}

// TokensToday is the install-wide input+output token total for today (UTC).
func (s *Service) TokensToday(ctx context.Context) (int64, error) {
	return s.repo.TokensForDay(ctx, Day(s.now()))
}

// Usage returns per-day/user/workflow rows for the last days days (today
// included), newest first. days < 1 is clamped to 1.
func (s *Service) Usage(ctx context.Context, days int) ([]repositories.Row, error) {
	if days < 1 {
		days = 1
	}
	since := Day(s.now().AddDate(0, 0, -(days - 1)))
	return s.repo.ListSince(ctx, since)
}
