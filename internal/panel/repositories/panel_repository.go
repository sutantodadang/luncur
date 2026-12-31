// Package repositories defines panel certificate, setting and ingress apply contracts.
package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/render"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type Certificate struct {
	CertStatus    string
	CertError     string
	CertExpiresAt string
	CertFailures  int
	CertRetryAt   int64
}

type Repository interface {
	PanelCertificate(ctx context.Context) (string, Certificate, error)
	GetSetting(ctx context.Context, key string) (string, error)
	Apply(ctx context.Context, namespace string, objects []render.Object) error
}
