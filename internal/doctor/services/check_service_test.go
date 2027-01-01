package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/doctor/repositories"
)

type fakeDoctorData struct {
	pingErr     error
	stuck       []repositories.StuckDeployment
	domains     []repositories.Certificate
	panelHost   string
	panel       repositories.Certificate
	settings    map[string]string
	settingsErr error
}

func (f *fakeDoctorData) Ping(context.Context) error { return f.pingErr }
func (f *fakeDoctorData) StuckDeployments(context.Context, int) ([]repositories.StuckDeployment, error) {
	return f.stuck, nil
}
func (f *fakeDoctorData) Domains(context.Context) ([]repositories.Certificate, error) {
	return f.domains, nil
}
func (f *fakeDoctorData) PanelCertificate(context.Context) (string, repositories.Certificate, error) {
	return f.panelHost, f.panel, nil
}
func (f *fakeDoctorData) Setting(_ context.Context, key string) (string, error) {
	if f.settingsErr != nil {
		return "", f.settingsErr
	}
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", repositories.ErrSettingMissing
}

type fakeKube struct {
	total, ready   int
	notReady       []string
	err            error
	namespace, sel string
}

func (f *fakeKube) NodesReady(context.Context) (int, []string, error) {
	return f.total, f.notReady, f.err
}
func (f *fakeKube) ReadyPods(_ context.Context, ns, sel string) (int, int, error) {
	f.namespace, f.sel = ns, sel
	return f.ready, f.total, f.err
}

type fakeRegistry struct {
	repos []string
	err   error
}

func (f *fakeRegistry) Repositories(context.Context) ([]string, error) { return f.repos, f.err }

func TestDoctorServiceHealthyOrderAndGatewayMode(t *testing.T) {
	data := &fakeDoctorData{settings: map[string]string{
		"smtp_host": "smtp.example.com", "notify_url": "https://hook", "backup_schedule": "daily", "gateway_provider": "seimbang",
	}}
	kube := &fakeKube{total: 2, ready: 1}
	reg := &fakeRegistry{repos: []string{"a", "b"}}
	svc := NewCheckService(data, kube, reg)
	checks := svc.Run(context.Background())
	want := []string{"database", "kubernetes", "registry", "builds", "ingress", "certificates", "smtp", "notifications", "backups"}
	if len(checks) != len(want) {
		t.Fatalf("checks = %+v", checks)
	}
	for i, c := range checks {
		if c.Name != want[i] {
			t.Fatalf("check[%d] = %s, want %s", i, c.Name, want[i])
		}
		if c.Status != "ok" {
			t.Errorf("%s = %+v, want ok", c.Name, c)
		}
	}
	if kube.namespace != "seimbang-system" || kube.sel != "app.kubernetes.io/name=seimbang" {
		t.Fatalf("ingress probe = %s %s", kube.namespace, kube.sel)
	}
}

func TestDoctorServiceFailuresWarnAndCertExpiry(t *testing.T) {
	soon := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	data := &fakeDoctorData{
		pingErr:   errors.New("db down"),
		stuck:     []repositories.StuckDeployment{{ID: "d1"}},
		domains:   []repositories.Certificate{{Host: "app.example.org", Status: "issued", ExpiresAt: soon}},
		panelHost: "panel.example.org",
		panel:     repositories.Certificate{Status: "failed"},
	}
	svc := NewCheckService(data, nil, &fakeRegistry{err: errors.New("registry down")})
	svc.now = func() time.Time { return time.Now() }
	checks := svc.Run(context.Background())
	byName := map[string]Check{}
	for _, c := range checks {
		byName[c.Name] = c
	}
	if byName["database"].Status != "fail" || byName["kubernetes"].Status != "fail" || byName["registry"].Status != "fail" {
		t.Fatalf("expected failures: %+v", byName)
	}
	if byName["builds"].Status != "warn" || !strings.Contains(byName["builds"].Detail, "d1") {
		t.Fatalf("builds = %+v", byName["builds"])
	}
	if byName["certificates"].Status != "warn" || !strings.Contains(byName["certificates"].Detail, "app.example.org") || !strings.Contains(byName["certificates"].Detail, "panel.example.org") {
		t.Fatalf("certificates = %+v", byName["certificates"])
	}
	if byName["smtp"].Status != "warn" || byName["backups"].Status != "warn" {
		t.Fatalf("settings checks = %+v", byName)
	}
}
