// Package repositories defines workload hardening settings/policy and cluster contracts.
package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/render"
)

type AppPolicy struct {
	Probe          string
	RolloutTimeout int
	Security       string
}

type Repository interface {
	GetSetting(ctx context.Context, key string) (string, error)
	GetAppPolicy(ctx context.Context, appID int64) (AppPolicy, error)
	Apply(ctx context.Context, namespace string, objects []render.Object) error
	ServerVersionAtLeast(major, minor int) bool
}
