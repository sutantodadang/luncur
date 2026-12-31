// Package services contains DNS provider selection and construction from settings.
package services

import (
	"errors"
	"fmt"

	"github.com/sutantodadang/luncur/internal/dns"
	"github.com/sutantodadang/luncur/internal/dnsprovider/repositories"
)

// ErrNoDNS means dns_provider is none/unset — a valid steady state, not a
// configuration error.
var ErrNoDNS = errors.New("no dns provider configured")

type Dependencies struct {
	Repository repositories.Repository
}

type Service interface {
	ProviderName() string
	PlainSetting(key string) (string, error)
	Provider() (dns.Provider, error)
}

type DNSProviderService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *DNSProviderService {
	return &DNSProviderService{deps: deps}
}

// ProviderName reads the install-level dns_provider setting.
func (s *DNSProviderService) ProviderName() string {
	v, err := s.deps.Repository.GetSetting("dns_provider")
	if err != nil || v == "" {
		return "none"
	}
	return v
}

// PlainSetting reads a non-sealed setting, mapping ErrNotFound to a
// missing-key error mentioning the key.
func (s *DNSProviderService) PlainSetting(key string) (string, error) {
	v, err := s.deps.Repository.GetSetting(key)
	if errors.Is(err, repositories.ErrNotFound) {
		return "", fmt.Errorf("%s not set", key)
	}
	return v, err
}

// Provider is the default dnsProvider factory: build the configured provider
// from (sealed) settings. ErrNoDNS when none.
func (s *DNSProviderService) Provider() (dns.Provider, error) {
	switch s.ProviderName() {
	case "cloudflare":
		token, err := s.deps.Repository.ReadSecret("dns_cloudflare_token")
		if err != nil {
			return nil, fmt.Errorf("dns_cloudflare_token: %w", err)
		}
		return &dns.Cloudflare{Token: token}, nil
	case "route53":
		access, err := s.PlainSetting("dns_route53_access_key")
		if err != nil {
			return nil, err
		}
		secretKey, err := s.deps.Repository.ReadSecret("dns_route53_secret_key")
		if err != nil {
			return nil, fmt.Errorf("dns_route53_secret_key: %w", err)
		}
		region, _ := s.deps.Repository.GetSetting("dns_route53_region") // optional, default us-east-1
		return &dns.Route53{AccessKey: access, SecretKey: secretKey, Region: region}, nil
	case "rfc2136":
		server, err := s.PlainSetting("dns_rfc2136_server")
		if err != nil {
			return nil, err
		}
		name, err := s.PlainSetting("dns_rfc2136_tsig_name")
		if err != nil {
			return nil, err
		}
		secretVal, err := s.deps.Repository.ReadSecret("dns_rfc2136_tsig_secret")
		if err != nil {
			return nil, fmt.Errorf("dns_rfc2136_tsig_secret: %w", err)
		}
		algo, _ := s.deps.Repository.GetSetting("dns_rfc2136_tsig_algo") // optional, default hmac-sha256
		return &dns.RFC2136{Server: server, TSIGName: name, TSIGSecret: secretVal, TSIGAlgo: algo}, nil
	case "desec":
		token, err := s.deps.Repository.ReadSecret("dns_desec_token")
		if err != nil {
			return nil, fmt.Errorf("dns_desec_token: %w", err)
		}
		return &dns.DeSEC{Token: token}, nil
	case "hetzner":
		token, err := s.deps.Repository.ReadSecret("dns_hetzner_token")
		if err != nil {
			return nil, fmt.Errorf("dns_hetzner_token: %w", err)
		}
		return &dns.Hetzner{Token: token}, nil
	case "digitalocean":
		token, err := s.deps.Repository.ReadSecret("dns_digitalocean_token")
		if err != nil {
			return nil, fmt.Errorf("dns_digitalocean_token: %w", err)
		}
		return &dns.DigitalOcean{Token: token}, nil
	default:
		return nil, ErrNoDNS
	}
}
