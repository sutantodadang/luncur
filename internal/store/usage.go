package store

import (
	"context"
	"time"

	"github.com/sutantodadang/luncur/internal/appusage/repositories"
	"github.com/sutantodadang/luncur/internal/appusage/services"
)

// UsageHour is one app's per-pod resource usage aggregate for an hour.
type UsageHour = repositories.UsageHour

// UsageSummary is an app's usage over a window: the highest hourly p95
// CPU and the peak memory, per pod.
type UsageSummary = repositories.UsageSummary

func (s *Store) usageService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// UpsertUsageHour stores (or replaces) an app's aggregate for an hour and
// prunes aggregates older than 30 days.
func (s *Store) UpsertUsageHour(appID int64, u UsageHour) error {
	return s.usageService().UpsertHour(context.Background(), appID, u)
}

// AppUsageSummary summarizes an app's hourly aggregates since `since`.
func (s *Store) AppUsageSummary(appID int64, since time.Time) (UsageSummary, error) {
	return s.usageService().Summary(context.Background(), appID, since)
}
