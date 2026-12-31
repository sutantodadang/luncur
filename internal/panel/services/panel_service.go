// Package services contains panel domain validation, TLS decision and ingress apply orchestration.
package services

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/panel/repositories"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/up"
)

// TLSSecret is the TLS Secret luncur's own panel Ingress uses once its
// custom panel_domain has an issued builtin cert.
const TLSSecret = "luncur-panel-tls"

// panelHostnameRe mirrors store.AddDomain's hostname rule (see
// internal/store/domains.go's hostnameRe) minus wildcard support — the panel
// domain is a single custom host, never a wildcard.
var panelHostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// ValidPanelDomain accepts "" (clears the custom panel domain) or a
// lowercase, non-wildcard hostname.
func ValidPanelDomain(v string) bool {
	if v == "" {
		return true
	}
	if v != strings.ToLower(v) || strings.Contains(v, "*") {
		return false
	}
	return panelHostnameRe.MatchString(v)
}

type Dependencies struct {
	Repository      repositories.Repository
	KubeAvailable   func() bool
	ExternalIP      string
	SystemNamespace string
	CertProvider    func() string
	KickPanel       func(host string)
}

type Service interface {
	ApplyIngress(ctx context.Context) error
	DomainChanged(ctx context.Context) error
}

type PanelService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *PanelService {
	if deps.CertProvider == nil {
		deps.CertProvider = func() string { return "builtin" }
	}
	return &PanelService{deps: deps}
}

// ApplyIngress (re)applies luncur's own panel Ingress: the base sslip.io host
// plus the configured panel_domain, with a TLS block once its builtin cert is
// issued. A nil kube client (tests, no cluster wired) is a no-op.
func (s *PanelService) ApplyIngress(ctx context.Context) error {
	if s.deps.KubeAvailable != nil && !s.deps.KubeAvailable() {
		return nil
	}
	host, state, err := s.deps.Repository.PanelCertificate(ctx)
	if err != nil {
		return err
	}
	obj, err := up.PanelIngress(s.deps.ExternalIP, host, tlsSecretFor(host, state))
	if err != nil {
		return err
	}
	return s.deps.Repository.Apply(ctx, s.deps.SystemNamespace, []render.Object{obj})
}

func tlsSecretFor(host string, state repositories.Certificate) string {
	if host != "" && state.CertStatus != "external" && hasBuiltinTLS(state) {
		return TLSSecret
	}
	return ""
}

func hasBuiltinTLS(c repositories.Certificate) bool {
	if c.CertStatus == "external" {
		return false
	}
	if c.CertStatus == "issued" && c.CertExpiresAt == "" {
		return true
	}
	expiry, err := time.Parse(time.RFC3339, c.CertExpiresAt)
	return err == nil && time.Now().Before(expiry)
}

// DomainChanged assumes the hostname was already saved and its certificate
// state reset, then reapplies the panel Ingress and kicks issuance for a
// builtin provider.
func (s *PanelService) DomainChanged(ctx context.Context) error {
	host, err := s.deps.Repository.GetSetting(ctx, "panel_domain")
	if err != nil {
		return err
	}
	if err := s.ApplyIngress(ctx); err != nil {
		return err
	}
	if host != "" && s.deps.CertProvider() == "builtin" && s.deps.KickPanel != nil {
		s.deps.KickPanel(host)
	}
	return nil
}
