package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/certificates/repositories"
)

type fakeCertRepo struct {
	lastHost    string
	lastAppID   int64
	lastCertID  int64
	lastStatus  string
	lastCertErr string
	lastExpires string
	lastDomain  repositories.Domain
	lastState   repositories.CertificateState
	lastPanel   string
	lastChange  bool
	addErr      error
	panelHost   string
	panelState  repositories.CertificateState
	panelErr    error
}

func (f *fakeCertRepo) AddDomain(_ context.Context, appID int64, hostname string) (repositories.Domain, error) {
	f.lastAppID, f.lastHost = appID, hostname
	if f.addErr != nil {
		return repositories.Domain{}, f.addErr
	}
	return repositories.Domain{ID: 7, AppID: appID, Hostname: hostname, CertificateState: repositories.CertificateState{CertStatus: "none"}}, nil
}

func (f *fakeCertRepo) ListDomains(context.Context, int64) ([]repositories.Domain, error) {
	return []repositories.Domain{{ID: 1}}, nil
}

func (f *fakeCertRepo) AllDomains(context.Context) ([]repositories.Domain, error) {
	return []repositories.Domain{{ID: 2}}, nil
}

func (f *fakeCertRepo) DeleteDomain(_ context.Context, appID int64, hostname string) error {
	f.lastAppID, f.lastHost = appID, hostname
	return nil
}

func (f *fakeCertRepo) SetDomainCert(_ context.Context, id int64, status, certErr, expiresAt string) error {
	f.lastCertID, f.lastStatus, f.lastCertErr, f.lastExpires = id, status, certErr, expiresAt
	return nil
}

func (f *fakeCertRepo) SaveDomainCertificate(_ context.Context, d repositories.Domain, c repositories.CertificateState) error {
	f.lastDomain, f.lastState = d, c
	return nil
}

func (f *fakeCertRepo) PanelCertificate(context.Context) (string, repositories.CertificateState, error) {
	return f.panelHost, f.panelState, f.panelErr
}

func (f *fakeCertRepo) SetPanelDomain(_ context.Context, host, status string) error {
	f.lastPanel, f.lastChange = host, true
	return nil
}

func (f *fakeCertRepo) SavePanelCertificate(_ context.Context, host string, c repositories.CertificateState) error {
	f.lastPanel, f.lastState = host, c
	return nil
}

func TestAddDomainNormalizesHostnames(t *testing.T) {
	repo := &fakeCertRepo{}
	svc := NewService(repo)
	ctx := context.Background()

	for input, want := range map[string]string{
		"WWW.Example.com": "www.example.com",
		" *.Example.COM ": "*.example.com",
	} {
		d, err := svc.AddDomain(ctx, 3, input)
		if err != nil {
			t.Fatalf("AddDomain(%q): %v", input, err)
		}
		if repo.lastHost != want || d.Hostname != want || d.CertStatus != "none" || d.ID != 7 {
			t.Fatalf("AddDomain(%q) = %+v, repo host = %q, want %q", input, d, repo.lastHost, want)
		}
	}
}

func TestAddDomainRejectsInvalidHostnames(t *testing.T) {
	repo := &fakeCertRepo{}
	svc := NewService(repo)
	for _, bad := range []string{
		"", "nodot", "-x.example.com", "x..com", "ex ample.com",
		"*", "*.", "*.*.example.com", "foo.*.example.com", "*example.com",
	} {
		if _, err := svc.AddDomain(context.Background(), 1, bad); err == nil || err.Error() != `invalid hostname "`+bad+`"` {
			t.Fatalf("AddDomain(%q) err = %v", bad, err)
		}
	}
	if repo.lastAppID != 0 || repo.lastHost != "" {
		t.Fatal("repo called for invalid hostname")
	}
}

func TestAddDomainMapsDuplicate(t *testing.T) {
	svc := NewService(&fakeCertRepo{addErr: repositories.ErrDuplicate})
	_, err := svc.AddDomain(context.Background(), 1, "WWW.Example.com")
	if err == nil || err.Error() != `hostname "www.example.com" is already registered` {
		t.Fatalf("duplicate err = %v", err)
	}
}

func TestDeleteDomainLowercasesHostname(t *testing.T) {
	repo := &fakeCertRepo{}
	svc := NewService(repo)
	if err := svc.DeleteDomain(context.Background(), 5, "WWW.Example.COM"); err != nil {
		t.Fatal(err)
	}
	if repo.lastAppID != 5 || repo.lastHost != "www.example.com" {
		t.Fatalf("delete got app=%d host=%q", repo.lastAppID, repo.lastHost)
	}
}

func TestDelegationAndErrorPassthrough(t *testing.T) {
	sentinel := errors.New("boom")
	repo := &fakeCertRepo{panelErr: sentinel}
	svc := NewService(repo)
	ctx := context.Background()

	if list, err := svc.ListDomains(ctx, 1); err != nil || len(list) != 1 || list[0].ID != 1 {
		t.Fatalf("ListDomains = %+v, %v", list, err)
	}
	if list, err := svc.AllDomains(ctx); err != nil || len(list) != 1 || list[0].ID != 2 {
		t.Fatalf("AllDomains = %+v, %v", list, err)
	}
	if err := svc.SetDomainCert(ctx, 4, "issued", "", "2027-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if repo.lastCertID != 4 || repo.lastStatus != "issued" || repo.lastExpires != "2027-01-01T00:00:00Z" {
		t.Fatalf("SetDomainCert args = %d %q %q", repo.lastCertID, repo.lastStatus, repo.lastExpires)
	}
	d := repositories.Domain{ID: 4, AppID: 2, Hostname: "a.example.com"}
	c := repositories.CertificateState{CertStatus: "failed", CertFailures: 2, CertRetryAt: 99}
	if err := svc.SaveDomainCertificate(ctx, d, c); err != nil {
		t.Fatal(err)
	}
	if repo.lastDomain != d || repo.lastState != c {
		t.Fatalf("SaveDomainCertificate args = %+v %+v", repo.lastDomain, repo.lastState)
	}
	if err := svc.SetPanelDomain(ctx, "panel.example.com", "none"); err != nil {
		t.Fatal(err)
	}
	if repo.lastPanel != "panel.example.com" || !repo.lastChange {
		t.Fatalf("SetPanelDomain args = %q change=%v", repo.lastPanel, repo.lastChange)
	}
	if err := svc.SavePanelCertificate(ctx, "panel.example.com", c); err != nil {
		t.Fatal(err)
	}
	if repo.lastState != c {
		t.Fatalf("SavePanelCertificate state = %+v", repo.lastState)
	}
	if _, _, err := svc.PanelCertificate(ctx); !errors.Is(err, sentinel) {
		t.Fatalf("PanelCertificate err = %v, want sentinel", err)
	}
}
