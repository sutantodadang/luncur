package server

import (
	"github.com/sutantodadang/luncur/internal/kube"
	panelrepositories "github.com/sutantodadang/luncur/internal/panel/repositories"
	panelservices "github.com/sutantodadang/luncur/internal/panel/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newPanelService(st *store.Store, kc *kube.Client) panelservices.Service {
	return panelservices.NewService(panelservices.Dependencies{
		Repository:      panelrepositories.NewStorePanelRepository(st, kc, s.gatewayService()),
		KubeAvailable:   func() bool { return s.kube != nil },
		ExternalIP:      s.externalIP,
		SystemNamespace: s.systemNamespace,
		CertProvider:    s.certProviderName,
		KickPanel: func(host string) {
			if s.certs != nil {
				s.certs.KickPanel(host)
			}
		},
	})
}

func (s *server) panelService() panelservices.Service {
	if s.panel == nil {
		s.panel = s.newPanelService(s.st, s.kube)
	}
	return s.panel
}
