package store

import (
	"context"

	"github.com/sutantodadang/luncur/internal/aiusage/repositories"
	"github.com/sutantodadang/luncur/internal/aiusage/services"
)

// AIUsageRow is one (day, user, workflow) usage aggregate.
type AIUsageRow = repositories.Row

func (s *Store) aiUsageService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// AddAIUsage records one assistant request's token usage under today's UTC
// day. userID 0 means a system-initiated request (notification summaries).
func (s *Store) AddAIUsage(userID int64, workflow string, inputTokens, outputTokens int64) error {
	return s.aiUsageService().AddUsage(context.Background(), userID, workflow, inputTokens, outputTokens)
}

// AITokensToday is the install-wide input+output token total for today (UTC).
func (s *Store) AITokensToday() (int64, error) {
	return s.aiUsageService().TokensToday(context.Background())
}

// AIUsage returns per-day/user/workflow rows for the last `days` days
// (today included), newest first.
func (s *Store) AIUsage(days int) ([]AIUsageRow, error) {
	return s.aiUsageService().Usage(context.Background(), days)
}
