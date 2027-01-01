// Package repositories defines notification settings read contracts.
package repositories

import "context"

type SettingsRepository interface {
	GetSetting(ctx context.Context, key string) (string, error)
}
