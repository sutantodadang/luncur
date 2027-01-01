package server

import (
	"context"

	panelservices "github.com/sutantodadang/luncur/internal/panel/services"
)

// panelTLSSecret is the TLS Secret luncur's own panel Ingress uses once its
// custom panel_domain has an issued builtin cert.
const panelTLSSecret = panelservices.TLSSecret

func validPanelDomain(v string) bool {
	return panelservices.ValidPanelDomain(v)
}

func (s *server) applyPanelIngress(ctx context.Context) error {
	return s.panelService().ApplyIngress(ctx)
}

func (s *server) panelDomainChanged(ctx context.Context) error {
	return s.panelService().DomainChanged(ctx)
}
