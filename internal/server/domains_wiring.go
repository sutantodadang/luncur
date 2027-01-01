package server

import (
	"context"

	domainsrepositories "github.com/sutantodadang/luncur/internal/domains/repositories"
	domainservices "github.com/sutantodadang/luncur/internal/domains/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newDomainsService(st *store.Store) domainservices.Service {
	return domainservices.NewService(domainservices.Dependencies{
		Repository: domainsrepositories.NewStoreDomainRepository(st),
		ExternalIP: s.externalIP,
		SyncIfLive: func(ctx context.Context, p store.Project, env store.Environment, a store.App) {
			s.syncIfLive(ctx, p, env, a)
		},
		KickCerts: func(p store.Project, env store.Environment, a store.App, d store.Domain) {
			if s.certs != nil {
				s.certs.Kick(p, env, a, d)
			}
		},
	})
}

// certSecretName is kept for server-side render/cert callers and tests.
func certSecretName(app, hostname string) string {
	return domainservices.CertSecretName(app, hostname)
}

// certProviderName reads the install-level provider setting.
func (s *server) certProviderName() string {
	if s.domains != nil {
		return s.domains.CertProviderName()
	}
	v, err := s.st.GetSetting("cert_provider")
	if err != nil || v == "" {
		return "builtin"
	}
	return v
}

// retryDomain is kept for cert manager tests that call the server method directly.
func (s *server) retryDomain(p store.Project, env store.Environment, a store.App, hostname string) error {
	return s.domains.RetryDomain(context.Background(), p, env, a, hostname)
}
