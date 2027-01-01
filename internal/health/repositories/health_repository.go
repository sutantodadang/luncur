// Package repositories defines app health-path persistence contracts.
package repositories

import "context"

type HealthRepository interface {
	SetHealthPath(ctx context.Context, appID int64, path string) error
}
