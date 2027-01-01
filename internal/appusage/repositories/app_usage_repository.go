// Package repositories defines per-app resource usage persistence contracts.
package repositories

import "context"

// UsageHour is one app's per-pod resource usage aggregate for an hour.
type UsageHour struct {
	Hour        string
	CPUP95Milli int64
	CPUMaxMilli int64
	MemMaxMB    int64
	Samples     int
}

// UsageSummary is an app's usage over a window: the highest hourly p95
// CPU and the peak memory, per pod.
type UsageSummary struct {
	Hours       int   `json:"hours"`
	CPUP95Milli int64 `json:"cpu_p95_millicores"`
	CPUMaxMilli int64 `json:"cpu_max_millicores"`
	MemMaxMB    int64 `json:"memory_max_mib"`
}

// Repository persists hourly per-app usage aggregates.
type Repository interface {
	UpsertHour(ctx context.Context, appID int64, u UsageHour) error
	DeleteBefore(ctx context.Context, hour string) error
	SummarySince(ctx context.Context, appID int64, since string) (UsageSummary, error)
}
