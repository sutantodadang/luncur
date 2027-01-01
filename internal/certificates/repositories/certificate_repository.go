// Package repositories defines custom-domain and panel certificate persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("duplicate domain")
)

// Domain is a custom hostname attached to an app, with TLS cert state.
type Domain struct {
	ID       int64
	AppID    int64
	Hostname string
	CertificateState
}

// CertificateState keeps the active leaf expiry separate from the latest attempt.
type CertificateState struct {
	CertStatus    string // none|pending|issued|failed|external
	CertError     string
	CertExpiresAt string // RFC3339, empty until issued
	CertFailures  int    `json:"-"`
	CertRetryAt   int64  `json:"-"` // Unix seconds, zero for an immediate attempt
}

// Repository persists app domains and the panel's own certificate state.
type Repository interface {
	AddDomain(ctx context.Context, appID int64, hostname string) (Domain, error)
	ListDomains(ctx context.Context, appID int64) ([]Domain, error)
	AllDomains(ctx context.Context) ([]Domain, error)
	DeleteDomain(ctx context.Context, appID int64, hostname string) error
	SetDomainCert(ctx context.Context, id int64, status, certErr, expiresAt string) error
	SaveDomainCertificate(ctx context.Context, d Domain, c CertificateState) error
	PanelCertificate(ctx context.Context) (string, CertificateState, error)
	SetPanelDomain(ctx context.Context, host, status string) error
	SavePanelCertificate(ctx context.Context, host string, c CertificateState) error
}
