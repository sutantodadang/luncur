package server

import (
	"context"
	"regexp"
	"strings"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/up"
)

// panelTLSSecret is the TLS Secret luncur's own panel Ingress uses once its
// custom panel_domain has an issued builtin cert.
const panelTLSSecret = "luncur-panel-tls"

// panelHostnameRe mirrors store.AddDomain's hostname rule (see
// internal/store/domains.go's hostnameRe) minus wildcard support — the panel
// domain is a single custom host, never a wildcard.
var panelHostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// validPanelDomain accepts "" (clears the custom panel domain) or a
// lowercase, non-wildcard hostname.
func validPanelDomain(v string) bool {
	if v == "" {
		return true
	}
	if v != strings.ToLower(v) || strings.Contains(v, "*") {
		return false
	}
	return panelHostnameRe.MatchString(v)
}

// applyPanelIngress (re)applies luncur's own panel Ingress: the base
// sslip.io host plus the configured panel_domain, with a TLS block once its
// builtin cert is issued. A nil kube client (tests, no cluster wired) is a
// no-op.
func (s *server) applyPanelIngress(ctx context.Context) error {
	if s.kube == nil {
		return nil
	}
	host, state, err := s.st.PanelCertificate()
	if err != nil {
		return err
	}
	tlsSecret := ""
	if host != "" && state.CertStatus != "external" && hasBuiltinTLS(state) {
		tlsSecret = panelTLSSecret
	}
	obj, err := up.PanelIngress(s.externalIP, host, tlsSecret)
	if err != nil {
		return err
	}
	objects, err := s.gatewayObjects([]render.Object{obj})
	if err != nil {
		return err
	}
	return s.applyGatewayObjects(ctx, s.systemNamespace, objects)
}

// setSetting has already saved the hostname and reset its certificate state.
func (s *server) panelDomainChanged(ctx context.Context) error {
	host, err := s.st.GetSetting("panel_domain")
	if err != nil {
		return err
	}
	if err := s.applyPanelIngress(ctx); err != nil {
		return err
	}

	if host != "" && s.certProviderName() == "builtin" && s.certs != nil {
		s.certs.KickPanel(host)
	}
	return nil
}
