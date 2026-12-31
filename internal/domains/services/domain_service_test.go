package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/domains/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeDomainRepo struct {
	repositories.Repository
	domains    []store.Domain
	settings   map[string]string
	addErr     error
	setCalls   []setCall
	listErr    error
	deleteErr  error
	deleted    string
	deletedApp int64
}

type setCall struct {
	id                  int64
	status, err, expiry string
}

func (f *fakeDomainRepo) AddDomain(_ context.Context, appID int64, hostname string) (store.Domain, error) {
	if f.addErr != nil {
		return store.Domain{}, f.addErr
	}
	if f.domains == nil {
		f.domains = []store.Domain{}
	}
	d := store.Domain{ID: int64(len(f.domains) + 1), AppID: appID, Hostname: hostname, CertificateState: store.CertificateState{CertStatus: "none"}}
	f.domains = append(f.domains, d)
	return d, nil
}

func (f *fakeDomainRepo) SetDomainCert(_ context.Context, id int64, status, certErr, expiresAt string) error {
	f.setCalls = append(f.setCalls, setCall{id, status, certErr, expiresAt})
	for i := range f.domains {
		if f.domains[i].ID == id {
			f.domains[i].CertStatus, f.domains[i].CertError, f.domains[i].CertExpiresAt = status, certErr, expiresAt
		}
	}
	return nil
}

func (f *fakeDomainRepo) ListDomains(context.Context, int64) ([]store.Domain, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]store.Domain(nil), f.domains...), nil
}

func (f *fakeDomainRepo) DeleteDomain(_ context.Context, appID int64, hostname string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	for i, d := range f.domains {
		if d.Hostname == hostname {
			f.deleted, f.deletedApp = hostname, appID
			f.domains = append(f.domains[:i], f.domains[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeDomainRepo) GetSetting(_ context.Context, key string) (string, error) {
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", errors.New("unset")
}

func TestAddDomainValidation(t *testing.T) {
	repo := &fakeDomainRepo{}
	svc := NewService(Dependencies{Repository: repo})
	ctx := context.Background()
	p, env := store.Project{ID: 1}, store.Environment{ID: 2}

	if _, _, err := svc.AddDomain(ctx, p, env, store.App{Kind: "web", Ejected: true}, "a.example.com"); !errors.Is(err, ErrAppEjected) {
		t.Fatalf("ejected err = %v", err)
	}
	if _, _, err := svc.AddDomain(ctx, p, env, store.App{Kind: "worker"}, "a.example.com"); err == nil || !strings.Contains(err.Error(), "only supported for web apps") {
		t.Fatalf("worker err = %v", err)
	} else if ke, ok := err.(*KindMismatchError); !ok || ke.Unwrap() == nil {
		t.Fatalf("worker err type = %T", err)
	}
	if _, _, err := svc.AddDomain(ctx, p, env, store.App{Kind: "web", Internal: true}, "a.example.com"); err == nil || !strings.Contains(err.Error(), "internal apps cannot have public domains") {
		t.Fatalf("internal err = %v", err)
	}
	if _, _, err := svc.AddDomain(ctx, p, env, store.App{Kind: "web"}, "*.example.com"); !errors.Is(err, ErrWildcardNeedsDNS) {
		t.Fatalf("wildcard err = %v", err)
	}
	if len(repo.domains) != 0 {
		t.Fatalf("store mutated on rejected add: %+v", repo.domains)
	}
}

func TestAddDomainPolicyHooksAndCertProvider(t *testing.T) {
	repo := &fakeDomainRepo{settings: map[string]string{
		"cert_provider": "traefik",
		"dns_provider":  "cloudflare",
	}}
	var warningArgs []string
	var synced bool
	var kicked []store.Domain
	svc := NewService(Dependencies{
		Repository: repo,
		ExternalIP: "1.2.3.4",
		DNSWarning: func(_ context.Context, hostname, wantIP string, dns01 bool) string {
			warningArgs = []string{hostname, wantIP}
			if !dns01 {
				return "unexpected dns01=false"
			}
			return "proxied warning"
		},
		SyncIfLive: func(context.Context, store.Project, store.Environment, store.App) { synced = true },
		KickCerts:  func(_ store.Project, _ store.Environment, _ store.App, d store.Domain) { kicked = append(kicked, d) },
	})
	d, warning, err := svc.AddDomain(context.Background(), store.Project{ID: 1}, store.Environment{ID: 2}, store.App{ID: 3, Kind: "web"}, "www.example.com")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if warning != "proxied warning" || len(warningArgs) != 2 || warningArgs[1] != "1.2.3.4" {
		t.Fatalf("warning=%q args=%v", warning, warningArgs)
	}
	if d.CertStatus != "external" || len(repo.setCalls) != 1 || repo.setCalls[0].status != "external" {
		t.Fatalf("cert status=%q calls=%+v", d.CertStatus, repo.setCalls)
	}
	if !synced || len(kicked) != 1 || kicked[0].Hostname != "www.example.com" {
		t.Fatalf("synced=%v kicked=%+v", synced, kicked)
	}

	// Wildcard skips DNS warning and works with a provider configured.
	repo.settings["cert_provider"] = "builtin"
	warningArgs = nil
	d, warning, err = svc.AddDomain(context.Background(), store.Project{ID: 1}, store.Environment{ID: 2}, store.App{ID: 3, Kind: "web"}, "*.example.com")
	if err != nil || warning != "" || len(warningArgs) != 0 || d.Hostname != "*.example.com" {
		t.Fatalf("wildcard d=%+v warning=%q args=%v err=%v", d, warning, warningArgs, err)
	}
}

func TestRetryDeleteAndJSON(t *testing.T) {
	repo := &fakeDomainRepo{domains: []store.Domain{
		{ID: 9, AppID: 3, Hostname: "www.example.com", CertificateState: store.CertificateState{CertStatus: "failed", CertError: "boom", CertExpiresAt: "2027-01-01T00:00:00Z"}},
	}}
	var kicked []store.Domain
	var synced bool
	svc := NewService(Dependencies{
		Repository: repo,
		SyncIfLive: func(context.Context, store.Project, store.Environment, store.App) { synced = true },
		KickCerts:  func(_ store.Project, _ store.Environment, _ store.App, d store.Domain) { kicked = append(kicked, d) },
	})
	ctx := context.Background()
	p, env, app := store.Project{ID: 1}, store.Environment{ID: 2}, store.App{ID: 3}

	if err := svc.RetryDomain(ctx, p, env, app, "nope.example.com"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing retry err = %v", err)
	}
	if err := svc.RetryDomain(ctx, p, env, app, "www.example.com"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(repo.setCalls) != 1 || repo.setCalls[0].status != "none" || repo.setCalls[0].expiry != "2027-01-01T00:00:00Z" {
		t.Fatalf("set calls = %+v", repo.setCalls)
	}
	if len(kicked) != 1 || kicked[0].CertStatus != "none" || kicked[0].CertError != "" {
		t.Fatalf("kicked = %+v", kicked)
	}

	if err := svc.DeleteDomain(ctx, p, env, app, "nope.example.com"); !errors.Is(err, store.ErrNotFound) || synced {
		t.Fatalf("delete missing err=%v synced=%v", err, synced)
	}
	if err := svc.DeleteDomain(ctx, p, env, app, "www.example.com"); err != nil || !synced || repo.deleted != "www.example.com" || repo.deletedApp != 3 {
		t.Fatalf("delete err=%v synced=%v deleted=%q app=%d", err, synced, repo.deleted, repo.deletedApp)
	}

	got := DomainJSON(store.Domain{Hostname: "a.example.com", CertificateState: store.CertificateState{CertStatus: "none"}}, "warn")
	if got["hostname"] != "a.example.com" || got["dns_warning"] != "warn" {
		t.Fatalf("json = %+v", got)
	}
	if got := DomainJSON(store.Domain{Hostname: "a.example.com"}, ""); got["dns_warning"] != nil {
		t.Fatalf("empty warning included: %+v", got)
	}
	n1 := CertSecretName("web", "www.example.com")
	n2 := CertSecretName("web", "www.example.com")
	if n1 == "" || n1 != n2 {
		t.Fatal("cert secret name not deterministic")
	}
}
