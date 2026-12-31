// Package services contains custom-domain policy, DNS checks and cert orchestration.
package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/domains/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

var (
	ErrAppEjected       = errors.New("app is ejected from luncur management")
	ErrWildcardNeedsDNS = errors.New("wildcard domains require a configured dns_provider (settings: dns_provider)")
)

type KindMismatchError struct{ Err error }

func (e *KindMismatchError) Error() string { return e.Err.Error() }
func (e *KindMismatchError) Unwrap() error { return e.Err }

type Dependencies struct {
	Repository repositories.Repository
	ExternalIP string
	DNSWarning func(ctx context.Context, hostname, wantIP string, dns01 bool) string
	SyncIfLive func(ctx context.Context, p store.Project, env store.Environment, a store.App)
	KickCerts  func(p store.Project, env store.Environment, a store.App, d store.Domain)
}

type Service interface {
	AddDomain(ctx context.Context, p store.Project, env store.Environment, a store.App, hostname string) (store.Domain, string, error)
	ListDomains(ctx context.Context, a store.App) ([]store.Domain, error)
	DeleteDomain(ctx context.Context, p store.Project, env store.Environment, a store.App, hostname string) error
	RetryDomain(ctx context.Context, p store.Project, env store.Environment, a store.App, hostname string) error
	CertProviderName() string
}

type DomainService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *DomainService {
	if deps.DNSWarning == nil {
		deps.DNSWarning = DNSWarning
	}
	return &DomainService{deps: deps}
}

// CertSecretName is the TLS Secret an app's domain cert is stored in —
// deterministic so render and issuance agree without coordination.
func CertSecretName(app, hostname string) string {
	sum := sha256.Sum256([]byte(hostname))
	return "tls-" + app + "-" + hex.EncodeToString(sum[:])[:8]
}

// DNSWarning checks that hostname resolves to the advertised IP. Returns a
// human warning ("" when all good). Never blocks domain creation. dns01
// softens the mismatch message: issuance validates over DNS-01, so a
// proxied domain (e.g. Cloudflare) resolving to the proxy's IPs is
// expected — claiming "issuance will fail" there is simply wrong.
func DNSWarning(ctx context.Context, hostname, wantIP string, dns01 bool) string {
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs, err := (&net.Resolver{}).LookupHost(rctx, hostname)
	if err != nil {
		return fmt.Sprintf("DNS lookup failed for %s — point an A record at %s", hostname, wantIP)
	}
	if slices.Contains(addrs, wantIP) {
		return ""
	}
	if dns01 {
		return fmt.Sprintf("%s resolves to %v, not %s — fine if the domain is proxied (e.g. Cloudflare); certs are validated over DNS-01", hostname, addrs, wantIP)
	}
	return fmt.Sprintf("%s resolves to %v, not %s — TLS issuance will fail until DNS points here", hostname, addrs, wantIP)
}

func DomainJSON(d store.Domain, warning string) map[string]any {
	out := map[string]any{
		"hostname": d.Hostname, "cert_status": d.CertStatus,
		"cert_error": d.CertError, "cert_expires_at": d.CertExpiresAt,
	}
	if warning != "" {
		out["dns_warning"] = warning
	}
	return out
}

func (s *DomainService) CertProviderName() string {
	v, err := s.deps.Repository.GetSetting(context.Background(), "cert_provider")
	if err != nil || v == "" {
		return "builtin"
	}
	return v
}

func (s *DomainService) dnsProviderName(ctx context.Context) string {
	v, err := s.deps.Repository.GetSetting(ctx, "dns_provider")
	if err != nil || v == "" {
		return "none"
	}
	return v
}

func (s *DomainService) AddDomain(ctx context.Context, p store.Project, env store.Environment, a store.App, hostname string) (store.Domain, string, error) {
	if a.Ejected {
		return store.Domain{}, "", ErrAppEjected
	}
	if a.Kind != "web" {
		return store.Domain{}, "", &KindMismatchError{fmt.Errorf("domains are only supported for web apps")}
	}
	if a.Internal {
		return store.Domain{}, "", &KindMismatchError{fmt.Errorf("internal apps cannot have public domains")}
	}
	isWildcard := strings.HasPrefix(strings.TrimSpace(hostname), "*.")
	dnsProvider := s.dnsProviderName(ctx)
	if isWildcard && dnsProvider == "none" {
		return store.Domain{}, "", ErrWildcardNeedsDNS
	}
	d, err := s.deps.Repository.AddDomain(ctx, a.ID, hostname)
	if err != nil {
		return store.Domain{}, "", err
	}
	// Non-builtin providers own issuance — mark the row so the UI/CLI show
	// "external" instead of a forever-"none".
	if s.CertProviderName() != "builtin" {
		if err := s.deps.Repository.SetDomainCert(ctx, d.ID, "external", "", ""); err == nil {
			d.CertStatus = "external"
		}
	}
	warning := ""
	if !isWildcard {
		// A wildcard can't be resolved directly; skip the A-record check.
		warning = s.deps.DNSWarning(ctx, d.Hostname, s.deps.ExternalIP, dnsProvider != "none")
	}
	if s.deps.SyncIfLive != nil {
		s.deps.SyncIfLive(ctx, p, env, a)
	}
	if s.deps.KickCerts != nil {
		s.deps.KickCerts(p, env, a, d)
	}
	return d, warning, nil
}

func (s *DomainService) ListDomains(ctx context.Context, a store.App) ([]store.Domain, error) {
	return s.deps.Repository.ListDomains(ctx, a.ID)
}

func (s *DomainService) DeleteDomain(ctx context.Context, p store.Project, env store.Environment, a store.App, hostname string) error {
	if err := s.deps.Repository.DeleteDomain(ctx, a.ID, hostname); err != nil {
		return err
	}
	if s.deps.SyncIfLive != nil {
		s.deps.SyncIfLive(ctx, p, env, a)
	}
	return nil
}

// RetryDomain resets hostname's cert status to "none" and nudges the cert
// manager. Returns store.ErrNotFound if hostname isn't one of the app's
// domains. The caller must have already checked the app isn't ejected and
// the provider is "builtin".
func (s *DomainService) RetryDomain(ctx context.Context, p store.Project, env store.Environment, a store.App, hostname string) error {
	list, err := s.deps.Repository.ListDomains(ctx, a.ID)
	if err != nil {
		return err
	}
	for _, d := range list {
		if d.Hostname == hostname {
			if err := s.deps.Repository.SetDomainCert(ctx, d.ID, "none", "", d.CertExpiresAt); err != nil {
				return err
			}
			d.CertStatus, d.CertError = "none", ""
			if s.deps.KickCerts != nil {
				s.deps.KickCerts(p, env, a, d)
			}
			return nil
		}
	}
	return store.ErrNotFound
}
