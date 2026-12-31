package server

import (
	"github.com/sutantodadang/luncur/internal/dns"
	dnsproviderrepositories "github.com/sutantodadang/luncur/internal/dnsprovider/repositories"
	dnsproviderservices "github.com/sutantodadang/luncur/internal/dnsprovider/services"
	"github.com/sutantodadang/luncur/internal/store"
)

// errNoDNS is kept for existing server callers/tests.
var errNoDNS = dnsproviderservices.ErrNoDNS

func (s *server) newDNSProviderService(st *store.Store, secrets dnsproviderrepositories.SecretReader) dnsproviderservices.Service {
	return dnsproviderservices.NewService(dnsproviderservices.Dependencies{
		Repository: dnsproviderrepositories.NewStoreDNSProviderRepository(st, secrets),
	})
}

func (s *server) dnsProviderService() dnsproviderservices.Service {
	if s.dnsProviderSvc == nil {
		s.dnsProviderSvc = s.newDNSProviderService(s.st, s.settingSecrets)
	}
	return s.dnsProviderSvc
}

// dnsProviderName reads the install-level dns_provider setting.
func (s *server) dnsProviderName() string {
	return s.dnsProviderService().ProviderName()
}

// plainSetting reads a non-sealed setting, mapping store.ErrNotFound to a
// missing-key error mentioning the key.
func (s *server) plainSetting(key string) (string, error) {
	return s.dnsProviderService().PlainSetting(key)
}

// dnsProviderFromSettings is the default dnsProvider factory: build the
// configured provider from (sealed) settings. errNoDNS when none.
func (s *server) dnsProviderFromSettings() (dns.Provider, error) {
	return s.dnsProviderService().Provider()
}
