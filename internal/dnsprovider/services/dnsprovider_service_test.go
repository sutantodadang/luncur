package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/dns"
	"github.com/sutantodadang/luncur/internal/dnsprovider/repositories"
)

type fakeRepo struct {
	settings  map[string]string
	secrets   map[string]string
	getErr    error
	secretErr error
}

func (f *fakeRepo) GetSetting(key string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", repositories.ErrNotFound
}

func (f *fakeRepo) ReadSecret(key string) (string, error) {
	if f.secretErr != nil {
		return "", f.secretErr
	}
	if v, ok := f.secrets[key]; ok {
		return v, nil
	}
	return "", errors.New("secret not found")
}

func TestProviderNameDefaults(t *testing.T) {
	svc := NewService(Dependencies{Repository: &fakeRepo{}})
	if got := svc.ProviderName(); got != "none" {
		t.Fatalf("unset provider name = %q, want none", got)
	}
	svc = NewService(Dependencies{Repository: &fakeRepo{settings: map[string]string{"dns_provider": "none"}}})
	if got := svc.ProviderName(); got != "none" {
		t.Fatalf("none provider name = %q", got)
	}
	svc = NewService(Dependencies{Repository: &fakeRepo{settings: map[string]string{"dns_provider": "cloudflare"}}})
	if got := svc.ProviderName(); got != "cloudflare" {
		t.Fatalf("provider name = %q", got)
	}
	svc = NewService(Dependencies{Repository: &fakeRepo{getErr: errors.New("db down")}})
	if got := svc.ProviderName(); got != "none" {
		t.Fatalf("error provider name = %q, want none", got)
	}
}

func TestPlainSetting(t *testing.T) {
	repo := &fakeRepo{settings: map[string]string{"k": "v"}}
	svc := NewService(Dependencies{Repository: repo})
	if got, err := svc.PlainSetting("k"); err != nil || got != "v" {
		t.Fatalf("present = %q, %v", got, err)
	}
	if _, err := svc.PlainSetting("missing"); err == nil || err.Error() != "missing not set" {
		t.Fatalf("missing err = %v", err)
	}
	boom := errors.New("boom")
	repo.getErr = boom
	if _, err := svc.PlainSetting("k"); !errors.Is(err, boom) {
		t.Fatalf("propagated err = %v, want boom", err)
	}
}

func TestNoProvider(t *testing.T) {
	for _, settings := range []map[string]string{nil, {"dns_provider": "none"}, {"dns_provider": "unknown"}} {
		svc := NewService(Dependencies{Repository: &fakeRepo{settings: settings}})
		if _, err := svc.Provider(); !errors.Is(err, ErrNoDNS) {
			t.Fatalf("settings=%v err=%v, want ErrNoDNS", settings, err)
		}
	}
}

func TestCloudflareProvider(t *testing.T) {
	repo := &fakeRepo{settings: map[string]string{"dns_provider": "cloudflare"}, secrets: map[string]string{"dns_cloudflare_token": "tok123"}}
	svc := NewService(Dependencies{Repository: repo})
	p, err := svc.Provider()
	if err != nil {
		t.Fatal(err)
	}
	cf, ok := p.(*dns.Cloudflare)
	if !ok || cf.Token != "tok123" {
		t.Fatalf("provider = %#v", p)
	}

	repo.secrets = nil
	if _, err := svc.Provider(); err == nil || errors.Is(err, ErrNoDNS) || !strings.HasPrefix(err.Error(), "dns_cloudflare_token: ") {
		t.Fatalf("missing token err = %v", err)
	}
}

func TestRoute53Provider(t *testing.T) {
	repo := &fakeRepo{
		settings: map[string]string{
			"dns_provider":           "route53",
			"dns_route53_access_key": "AK",
			"dns_route53_region":     "eu-west-1",
		},
		secrets: map[string]string{"dns_route53_secret_key": "SK"},
	}
	svc := NewService(Dependencies{Repository: repo})
	p, err := svc.Provider()
	if err != nil {
		t.Fatal(err)
	}
	r53, ok := p.(*dns.Route53)
	if !ok || r53.AccessKey != "AK" || r53.SecretKey != "SK" || r53.Region != "eu-west-1" {
		t.Fatalf("provider = %#v", p)
	}

	delete(repo.settings, "dns_route53_access_key")
	if _, err := svc.Provider(); err == nil || err.Error() != "dns_route53_access_key not set" {
		t.Fatalf("missing access key err = %v", err)
	}

	repo.settings["dns_route53_access_key"] = "AK"
	repo.secrets = nil
	if _, err := svc.Provider(); err == nil || !strings.HasPrefix(err.Error(), "dns_route53_secret_key: ") {
		t.Fatalf("missing secret err = %v", err)
	}
}

func TestRFC2136Provider(t *testing.T) {
	repo := &fakeRepo{
		settings: map[string]string{
			"dns_provider":          "rfc2136",
			"dns_rfc2136_server":    "ns1.example.com",
			"dns_rfc2136_tsig_name": "luncur",
			"dns_rfc2136_tsig_algo": "hmac-sha512",
		},
		secrets: map[string]string{"dns_rfc2136_tsig_secret": "c2Vj"},
	}
	svc := NewService(Dependencies{Repository: repo})
	p, err := svc.Provider()
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := p.(*dns.RFC2136)
	if !ok || rp.Server != "ns1.example.com" || rp.TSIGName != "luncur" || rp.TSIGSecret != "c2Vj" || rp.TSIGAlgo != "hmac-sha512" {
		t.Fatalf("provider = %#v", p)
	}

	delete(repo.settings, "dns_rfc2136_server")
	if _, err := svc.Provider(); err == nil || err.Error() != "dns_rfc2136_server not set" {
		t.Fatalf("missing server err = %v", err)
	}

	repo.settings["dns_rfc2136_server"] = "ns1.example.com"
	delete(repo.settings, "dns_rfc2136_tsig_name")
	if _, err := svc.Provider(); err == nil || err.Error() != "dns_rfc2136_tsig_name not set" {
		t.Fatalf("missing tsig name err = %v", err)
	}

	repo.settings["dns_rfc2136_tsig_name"] = "luncur"
	repo.secrets = nil
	if _, err := svc.Provider(); err == nil || !strings.HasPrefix(err.Error(), "dns_rfc2136_tsig_secret: ") {
		t.Fatalf("missing tsig secret err = %v", err)
	}
}

func TestTokenProviders(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		token    string
		provider func(dns.Provider) string
	}{
		{"desec", "dns_desec_token", "t1", func(p dns.Provider) string { return p.(*dns.DeSEC).Token }},
		{"hetzner", "dns_hetzner_token", "t2", func(p dns.Provider) string { return p.(*dns.Hetzner).Token }},
		{"digitalocean", "dns_digitalocean_token", "t3", func(p dns.Provider) string { return p.(*dns.DigitalOcean).Token }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{
				settings: map[string]string{"dns_provider": tc.name},
				secrets:  map[string]string{tc.key: tc.token},
			}
			svc := NewService(Dependencies{Repository: repo})
			p, err := svc.Provider()
			if err != nil {
				t.Fatal(err)
			}
			if got := tc.provider(p); got != tc.token {
				t.Fatalf("token = %q, want %q", got, tc.token)
			}
			repo.secrets = nil
			if _, err := svc.Provider(); err == nil || !strings.HasPrefix(err.Error(), tc.key+": ") {
				t.Fatalf("missing token err = %v", err)
			}
		})
	}
}
