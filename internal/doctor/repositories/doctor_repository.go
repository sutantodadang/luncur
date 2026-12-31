// Package repositories defines diagnostic data contracts and providers.
package repositories

import (
	"context"
	"errors"
)

// StuckDeployment is one build deployment stuck past the threshold.
type StuckDeployment struct {
	ID string
}

// Certificate is a host's certificate status and expiry.
type Certificate struct {
	Host      string
	Status    string
	ExpiresAt string
}

// DataRepository reads the persisted facts doctor checks inspect.
type DataRepository interface {
	Ping(ctx context.Context) error
	StuckDeployments(ctx context.Context, minutes int) ([]StuckDeployment, error)
	Domains(ctx context.Context) ([]Certificate, error)
	PanelCertificate(ctx context.Context) (host string, cert Certificate, err error)
	Setting(ctx context.Context, key string) (string, error)
}

// ErrSettingMissing is returned when a setting is not configured.
var ErrSettingMissing = errors.New("setting not found")
