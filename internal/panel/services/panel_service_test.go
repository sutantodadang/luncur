package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/panel/repositories"
	"github.com/sutantodadang/luncur/internal/render"
)

type fakePanelRepo struct {
	host       string
	cert       repositories.Certificate
	certErr    error
	settings   map[string]string
	settingErr error

	appliedNS      string
	appliedObjects []render.Object
	applyErr       error
}

func (f *fakePanelRepo) PanelCertificate(_ context.Context) (string, repositories.Certificate, error) {
	if f.certErr != nil {
		return "", repositories.Certificate{}, f.certErr
	}
	return f.host, f.cert, nil
}

func (f *fakePanelRepo) GetSetting(_ context.Context, key string) (string, error) {
	if f.settingErr != nil {
		return "", f.settingErr
	}
	return f.settings[key], nil
}

func (f *fakePanelRepo) Apply(_ context.Context, namespace string, objects []render.Object) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.appliedNS = namespace
	f.appliedObjects = append(f.appliedObjects, objects...)
	return nil
}

func TestValidPanelDomain(t *testing.T) {
	t.Parallel()
	cases := []struct {
		v    string
		want bool
	}{
		{"", true},
		{"panel.example.com", true},
		{"*.x.com", false},
		{"UPPER.example.com", false},
		{"not a host!", false},
	}
	for _, c := range cases {
		if got := ValidPanelDomain(c.v); got != c.want {
			t.Errorf("ValidPanelDomain(%q) = %v, want %v", c.v, got, c.want)
		}
	}
}

func TestApplyIngressTLSDecision(t *testing.T) {
	t.Parallel()
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	cases := []struct {
		name   string
		host   string
		cert   repositories.Certificate
		secret string
	}{
		{"no host", "", repositories.Certificate{CertStatus: "issued"}, ""},
		{"external", "panel.example.com", repositories.Certificate{CertStatus: "external", CertExpiresAt: future}, ""},
		{"issued without expiry", "panel.example.com", repositories.Certificate{CertStatus: "issued"}, TLSSecret},
		{"issued future expiry", "panel.example.com", repositories.Certificate{CertStatus: "pending", CertExpiresAt: future}, TLSSecret},
		{"expired", "panel.example.com", repositories.Certificate{CertStatus: "issued", CertExpiresAt: past}, ""},
		{"unparseable expiry", "panel.example.com", repositories.Certificate{CertStatus: "issued", CertExpiresAt: "bad"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			repo := &fakePanelRepo{host: c.host, cert: c.cert}
			svc := NewService(Dependencies{
				Repository:      repo,
				ExternalIP:      "1.2.3.4",
				SystemNamespace: "luncur-system",
			})
			if err := svc.ApplyIngress(context.Background()); err != nil {
				t.Fatal(err)
			}
			if repo.appliedNS != "luncur-system" || len(repo.appliedObjects) != 1 {
				t.Fatalf("applied ns=%q objects=%d", repo.appliedNS, len(repo.appliedObjects))
			}
			raw := string(repo.appliedObjects[0].JSON)
			if !strings.Contains(raw, `"host":"panel.1.2.3.4.sslip.io"`) {
				t.Fatalf("missing base host: %s", raw)
			}
			if c.host != "" && !strings.Contains(raw, `"host":"`+c.host+`"`) {
				t.Fatalf("missing custom host: %s", raw)
			}
			if c.secret == "" && strings.Contains(raw, `"secretName"`) {
				t.Fatalf("unexpected TLS block: %s", raw)
			}
			if c.secret != "" && !strings.Contains(raw, `"secretName":"`+c.secret+`"`) {
				t.Fatalf("missing TLS secret: %s", raw)
			}
		})
	}
}

func TestApplyIngressKubeUnavailableAndErrors(t *testing.T) {
	t.Parallel()
	repo := &fakePanelRepo{host: "panel.example.com", certErr: errors.New("read failed")}
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return false },
	})
	if err := svc.ApplyIngress(context.Background()); err != nil {
		t.Fatalf("kube unavailable should no-op: %v", err)
	}
	if len(repo.appliedObjects) != 0 {
		t.Fatal("applied while kube unavailable")
	}

	svc = NewService(Dependencies{Repository: repo})
	if err := svc.ApplyIngress(context.Background()); !errors.Is(err, repo.certErr) {
		t.Fatalf("cert err = %v", err)
	}

	repo = &fakePanelRepo{host: "panel.example.com", applyErr: errors.New("apply failed")}
	svc = NewService(Dependencies{Repository: repo, ExternalIP: "1.2.3.4"})
	if err := svc.ApplyIngress(context.Background()); !errors.Is(err, repo.applyErr) {
		t.Fatalf("apply err = %v", err)
	}
}

func TestDomainChangedKickPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		setting  string
		provider string
		kick     string
	}{
		{"builtin host", "panel.example.com", "builtin", "panel.example.com"},
		{"external provider", "panel.example.com", "cert-manager", ""},
		{"empty host", "", "builtin", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			repo := &fakePanelRepo{
				host:     c.setting,
				settings: map[string]string{"panel_domain": c.setting},
			}
			var kicked []string
			svc := NewService(Dependencies{
				Repository:      repo,
				ExternalIP:      "1.2.3.4",
				SystemNamespace: "luncur-system",
				CertProvider:    func() string { return c.provider },
				KickPanel:       func(host string) { kicked = append(kicked, host) },
			})
			if err := svc.DomainChanged(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(repo.appliedObjects) != 1 {
				t.Fatalf("ingress not applied: %d objects", len(repo.appliedObjects))
			}
			if c.kick == "" && len(kicked) != 0 {
				t.Fatalf("unexpected kick: %v", kicked)
			}
			if c.kick != "" && (len(kicked) != 1 || kicked[0] != c.kick) {
				t.Fatalf("kicked = %v, want %q", kicked, c.kick)
			}
		})
	}
}

func TestDomainChangedErrors(t *testing.T) {
	t.Parallel()
	settingErr := errors.New("setting failed")
	repo := &fakePanelRepo{settingErr: settingErr}
	svc := NewService(Dependencies{Repository: repo})
	if err := svc.DomainChanged(context.Background()); !errors.Is(err, settingErr) {
		t.Fatalf("setting err = %v", err)
	}

	applyErr := errors.New("apply failed")
	repo = &fakePanelRepo{
		host:     "panel.example.com",
		settings: map[string]string{"panel_domain": "panel.example.com"},
		applyErr: applyErr,
	}
	kicked := false
	svc = NewService(Dependencies{
		Repository: repo,
		KickPanel:  func(string) { kicked = true },
	})
	if err := svc.DomainChanged(context.Background()); !errors.Is(err, applyErr) {
		t.Fatalf("apply err = %v", err)
	}
	if kicked {
		t.Fatal("kicked cert despite apply failure")
	}
}
