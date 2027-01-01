package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/certificates/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestSQLiteRepositoryDomainsLifecycle(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p, err := st.CreateProject("proj")
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateApp(p.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	d, err := repo.AddDomain(ctx, a.ID, "www.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if d.ID == 0 || d.AppID != a.ID || d.Hostname != "www.example.com" || d.CertStatus != "none" {
		t.Fatalf("created domain = %+v", d)
	}
	if _, err := repo.AddDomain(ctx, a.ID, "www.example.com"); !errors.Is(err, repositories.ErrDuplicate) {
		t.Fatalf("duplicate = %v, want ErrDuplicate", err)
	}

	if err := repo.SetDomainCert(ctx, d.ID, "issued", "", "2027-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListDomains(ctx, a.ID)
	if err != nil || len(list) != 1 || list[0].CertStatus != "issued" || list[0].CertExpiresAt != "2027-01-01T00:00:00Z" {
		t.Fatalf("list = %+v, %v", list, err)
	}

	state := repositories.CertificateState{CertStatus: "failed", CertError: "boom", CertFailures: 2, CertRetryAt: 99}
	if err := repo.SaveDomainCertificate(ctx, d, state); err != nil {
		t.Fatal(err)
	}
	all, err := repo.AllDomains(ctx)
	if err != nil || len(all) != 1 || all[0].CertStatus != "failed" || all[0].CertError != "boom" || all[0].CertFailures != 2 || all[0].CertRetryAt != 99 {
		t.Fatalf("all = %+v, %v", all, err)
	}
	stale := d
	stale.Hostname = "other.example.com"
	if err := repo.SaveDomainCertificate(ctx, stale, state); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("stale save = %v, want ErrNotFound", err)
	}

	if err := repo.DeleteDomain(ctx, a.ID, "www.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteDomain(ctx, a.ID, "www.example.com"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestSQLiteRepositoryPanelCertificate(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	host, state, err := repo.PanelCertificate(ctx)
	if err != nil || host != "" || state != (repositories.CertificateState{}) {
		t.Fatalf("empty panel = %q %+v %v", host, state, err)
	}
	if err := repo.SavePanelCertificate(ctx, "panel.example.com", repositories.CertificateState{CertStatus: "issued"}); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("save before host = %v, want ErrNotFound", err)
	}
	if err := repo.SetPanelDomain(ctx, "panel.example.com", "issued"); err != nil {
		t.Fatal(err)
	}
	issued := repositories.CertificateState{CertStatus: "issued", CertExpiresAt: "2027-01-01T00:00:00Z", CertFailures: 2, CertRetryAt: 99}
	if err := repo.SavePanelCertificate(ctx, "panel.example.com", issued); err != nil {
		t.Fatal(err)
	}
	host, state, err = repo.PanelCertificate(ctx)
	if err != nil || host != "panel.example.com" || state != issued {
		t.Fatalf("panel = %q %+v %v", host, state, err)
	}
	if err := repo.SavePanelCertificate(ctx, "other.example.com", issued); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("wrong host save = %v, want ErrNotFound", err)
	}
	// Re-setting the same host to "none" keeps the leaf expiry but resets the retry schedule.
	if err := repo.SetPanelDomain(ctx, "panel.example.com", "none"); err != nil {
		t.Fatal(err)
	}
	_, state, err = repo.PanelCertificate(ctx)
	if err != nil || state.CertStatus != "none" || state.CertExpiresAt != "2027-01-01T00:00:00Z" || state.CertFailures != 0 || state.CertRetryAt != 0 {
		t.Fatalf("reset same host = %+v, %v", state, err)
	}
	// A new host does not inherit the previous host's expiry.
	if err := repo.SetPanelDomain(ctx, "new.example.com", "none"); err != nil {
		t.Fatal(err)
	}
	host, state, err = repo.PanelCertificate(ctx)
	if err != nil || host != "new.example.com" || state.CertStatus != "none" || state.CertExpiresAt != "" {
		t.Fatalf("new host = %q %+v %v", host, state, err)
	}
}
