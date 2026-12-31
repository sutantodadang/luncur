// Package repositories defines cron app control contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type App struct {
	ID            int64
	ProjectID     int64
	EnvironmentID int64
	Name          string
	Kind          string
	Ejected       bool
	Suspended     bool
	Namespace     string
}

type Run struct {
	Name           string `json:"name"`
	Status         string `json:"status"`
	StartTime      string `json:"start_time,omitempty"`
	CompletionTime string `json:"completion_time,omitempty"`
}

type CronRepository interface {
	SetSuspended(ctx context.Context, appID int64, suspend bool) error
	LatestDeploymentLive(ctx context.Context, appID int64) (bool, error)
	TriggerCronJob(ctx context.Context, namespace, app string, stamp int64) (string, error)
	CronRuns(ctx context.Context, namespace, app string) ([]Run, error)
}
