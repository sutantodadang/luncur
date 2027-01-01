package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/sutantodadang/luncur/internal/acme/acmetest"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestCertSweepRetriesFailedAppAndPanel(t *testing.T) {
	srv, st, _, _ := certTestServer(t)
	_, _, _, d := seedDomain(t, st, "app.example.org")
	if err := st.SetDomainCert(d.ID, "failed", "previous failure", ""); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"panel_domain": "panel.example.org", "panel_cert_status": "failed"} {
		if err := st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	srv.certs.sweep(context.Background())
	if len(srv.certs.jobs) != 2 {
		t.Fatalf("queued %d jobs, expected failed app and panel", len(srv.certs.jobs))
	}
	first, second := <-srv.certs.jobs, <-srv.certs.jobs
	if first.d.ID != d.ID || second.panelHost != "panel.example.org" {
		t.Fatalf("unexpected jobs %q and %q", first.d.Hostname, second.panelHost)
	}
}

func TestRenewalPreservesHTTPSAndExpiry(t *testing.T) {
	srv, st, patches, _ := certTestServer(t)
	p, env, a, d := seedDomain(t, st, "app.example.org")
	expiry := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	for _, status := range []string{"pending", "failed"} {
		if err := st.SetDomainCert(d.ID, status, "unavailable", expiry); err != nil {
			t.Fatal(err)
		}
		if got := srv.appURL(a); got != "https://"+d.Hostname {
			t.Errorf("%s lost HTTPS: %s", status, got)
		}
		for k, v := range map[string]string{"panel_domain": "panel.example.org", "panel_cert_status": status, "panel_cert_expires_at": expiry} {
			if err := st.SetSetting(k, v); err != nil {
				t.Fatal(err)
			}
		}
		rendered, err := srv.renderApp(p, env, a, "example/web:latest", false)
		if err != nil {
			t.Fatal(err)
		}
		bound := false
		for _, obj := range rendered.Objects {
			if obj.Kind == "Ingress" && strings.Contains(string(obj.JSON), certSecretName(a.Name, d.Hostname)) {
				bound = true
			}
		}
		if !bound {
			t.Errorf("%s detached app TLS", status)
		}
		before := len(patches.snapshot())
		if err := srv.applyPanelIngress(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !hasPatch(patches.snapshot()[before:], "ingresses", "luncur-system", "luncur", panelTLSSecret) {
			t.Errorf("%s detached panel TLS", status)
		}
	}
	if err := srv.retryDomain(p, env, a, d.Hostname); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListDomains(a.ID)
	if err != nil || len(list) != 1 || list[0].CertExpiresAt != expiry || !strings.HasPrefix(srv.appURL(a), "https://") {
		t.Fatalf("manual retry lost active cert: %+v %v", list, err)
	}
}

func TestDoctorWarnsAboutExpiringAppAndPanel(t *testing.T) {
	srv, st, _, _ := certTestServer(t)
	_, _, _, d := seedDomain(t, st, "app.example.org")
	expiry := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	if err := st.SetDomainCert(d.ID, "issued", "", expiry); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"panel_domain": "panel.example.org", "panel_cert_status": "issued", "panel_cert_expires_at": expiry} {
		if err := st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	var status, detail string
	for _, c := range srv.doctor.Run(context.Background()) {
		if c.Name == "certificates" {
			status, detail = c.Status, c.Detail
		}
	}
	if status != "warn" || !strings.Contains(detail, d.Hostname) || !strings.Contains(detail, "panel.example.org") || !strings.Contains(detail, "expir") {
		t.Fatalf("missing expiry warning: status=%s detail=%s", status, detail)
	}
}

func TestCertRetryScheduleSurvivesRestartAndResetsOnRecovery(t *testing.T) {
	srv, st, patches, _ := certTestServer(t)
	p, env, a, d := seedDomain(t, st, "app.example.org")
	now := time.Now().UTC().Truncate(time.Second)
	expiry := now.Add(5 * 24 * time.Hour).Format(time.RFC3339)
	if err := st.SetDomainCert(d.ID, "issued", "", expiry); err != nil {
		t.Fatal(err)
	}
	const panel = "panel.example.org"
	if err := st.SetPanelDomain(panel, "none"); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePanelCertificate(panel, store.CertificateState{CertStatus: "issued", CertExpiresAt: expiry}); err != nil {
		t.Fatal(err)
	}
	// Fail before order creation so a real CA is never contacted.
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer unavailable.Close()
	manager := func() *certManager {
		m := newCertManager(srv, unavailable.URL)
		m.now = func() time.Time { return now }
		srv.certs = m
		return m
	}
	states := func() []store.CertificateState {
		list, err := st.ListDomains(a.ID)
		if err != nil || len(list) != 1 {
			t.Fatalf("domains: %v %v", list, err)
		}
		host, c, err := st.PanelCertificate()
		if err != nil || host != panel {
			t.Fatalf("panel: %s %v", host, err)
		}
		return []store.CertificateState{list[0].CertificateState, c}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	m := manager()
	for i, delay := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 12 * time.Hour, 12 * time.Hour} {
		m.sweep(ctx)
		if len(m.jobs) != 2 {
			t.Fatalf("attempt %d queued %d jobs", i, len(m.jobs))
		}
		for range 2 {
			m.issue(ctx, <-m.jobs)
		}
		for _, state := range states() {
			if state.CertFailures != i+1 || state.CertRetryAt != now.Add(delay).Unix() || state.CertStatus != "failed" || state.CertExpiresAt != expiry {
				t.Fatalf("attempt %d state %+v", i, state)
			}
		}
		// Stale queued jobs cannot bypass the stored retry deadline.
		m.issue(ctx, certJob{p: p, env: env, a: a, d: d})
		m.issue(ctx, certJob{panelHost: panel})
		now = now.Add(delay - time.Second)
		m = manager()
		m.sweep(ctx)
		if len(m.jobs) != 0 {
			t.Fatal("early retry after restart")
		}
		now = now.Add(time.Second)
	}
	if hasPatch(patches.snapshot(), "secrets", env.Namespace, certSecretName(a.Name, d.Hostname)) || hasPatch(patches.snapshot(), "secrets", "luncur-system", panelTLSSecret) {
		t.Fatal("failed renewal overwrote a TLS Secret")
	}
	m.sweep(ctx)
	if len(m.jobs) != 2 {
		t.Fatalf("recovery queued %d jobs", len(m.jobs))
	}
	mux := httptest.NewServer(srv.handler())
	defer mux.Close()
	m.httpTransport = acmetest.ChallengeTransport(mux)
	for range 2 {
		ca := acmetest.New(t, strings.TrimPrefix(mux.URL, "http://"))
		m.directoryURL = ca.DirectoryURL()
		m.issue(ctx, <-m.jobs)
	}
	for _, state := range states() {
		if state.CertStatus != "issued" || state.CertFailures != 0 || state.CertRetryAt != 0 || state.CertError != "" || state.CertExpiresAt == expiry {
			t.Fatalf("recovery state %+v", state)
		}
	}
	if !hasPatch(patches.snapshot(), "secrets", env.Namespace, certSecretName(a.Name, d.Hostname)) || !hasPatch(patches.snapshot(), "secrets", "luncur-system", panelTLSSecret) {
		t.Fatal("recovered certificates missing")
	}
	m.sweep(ctx)
	if len(m.jobs) != 0 {
		t.Fatal("immediate repeat order after successful renewal")
	}
}

func TestPanelChangeDuringHTTP01DoesNotInstallOldCertificate(t *testing.T) {
	srv, st, patches, _ := certTestServer(t)
	const oldHost = "before.example.org"
	if err := srv.setSetting("panel_domain", oldHost); err != nil {
		t.Fatal(err)
	}
	reached := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	wait := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(reached) })
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		srv.certs.Challenges().ServeHTTP(w, r)
	}))
	defer wait.Close()
	mux := httptest.NewServer(srv.handler())
	defer mux.Close()
	ca := acmetest.New(t, strings.TrimPrefix(mux.URL, "http://"))
	srv.certs.directoryURL = ca.DirectoryURL()
	srv.certs.httpTransport = acmetest.ChallengeTransport(wait)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); srv.certs.issuePanel(ctx, oldHost) }()
	select {
	case <-reached:
	case <-ctx.Done():
		t.Fatal("missing self-check")
	}
	const newHost = "after.example.org"
	if err := srv.setSetting("panel_domain", newHost); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("issuance stuck")
	}
	host, c, err := st.PanelCertificate()
	if err != nil || host != newHost || c.CertStatus != "none" || c.CertExpiresAt != "" || c.CertFailures != 0 {
		t.Fatalf("new panel overwritten: %s %+v %v", host, c, err)
	}
	if hasPatch(patches.snapshot(), "secrets", "luncur-system", panelTLSSecret) {
		t.Fatal("late issuance wrote the old panel secret")
	}
}

func TestCertSweepSkipsNonBuiltinAndDeletedDomains(t *testing.T) {
	srv, st, patches, _ := certTestServer(t)
	_, _, a, d := seedDomain(t, st, "old.example.org")
	if err := st.SetDomainCert(d.ID, "failed", "temporary failure", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("cert_provider", "traefik"); err != nil {
		t.Fatal(err)
	}
	srv.certs.sweep(t.Context())
	if len(srv.certs.jobs) != 0 {
		t.Fatal("queued ACME for external provider")
	}
	if err := st.SetSetting("cert_provider", "builtin"); err != nil {
		t.Fatal(err)
	}
	srv.certs.sweep(t.Context())
	if len(srv.certs.jobs) != 1 {
		t.Fatal("missing retry")
	}
	if err := st.DeleteDomain(a.ID, d.Hostname); err != nil {
		t.Fatal(err)
	}
	srv.certs.issue(t.Context(), <-srv.certs.jobs)
	if len(patches.snapshot()) != 0 {
		t.Fatal("deleted domain triggered issuance")
	}
}

func TestFailedRenewalRestoresLegacyExpiryFromMatchingSecret(t *testing.T) {
	srv, st, _, cs := certTestServer(t)
	_, env, a, d := seedDomain(t, st, "app.example.org")
	if err := st.SetDomainCert(d.ID, "failed", "legacy failure", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPanelDomain("new.example.org", "failed"); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	for _, item := range []struct{ ns, name, host string }{
		{env.Namespace, certSecretName(a.Name, d.Hostname), d.Hostname},
		{"luncur-system", panelTLSSecret, "old.example.org"},
	} {
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: item.name, Namespace: item.ns}, Data: map[string][]byte{"tls.crt": selfSignedCertPEM(t, item.host, expires)}}
		if _, err := cs.CoreV1().Secrets(item.ns).Create(t.Context(), secret, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer unavailable.Close()
	srv.certs.directoryURL = unavailable.URL
	srv.certs.sweep(t.Context())
	if len(srv.certs.jobs) != 2 {
		t.Fatal("expected both retries")
	}
	for range 2 {
		srv.certs.issue(t.Context(), <-srv.certs.jobs)
	}
	domains, err := st.ListDomains(a.ID)
	if err != nil || len(domains) != 1 || domains[0].CertExpiresAt != expires.Format(time.RFC3339) || srv.appURL(a) != "https://"+d.Hostname {
		t.Fatalf("legacy cert not restored: %+v %v", domains, err)
	}
	_, panel, err := st.PanelCertificate()
	if err != nil || panel.CertExpiresAt != "" || hasBuiltinTLS(panel) {
		t.Fatalf("reused certificate for unrelated host: %+v %v", panel, err)
	}
}

func TestCertManualRetryOverridesBackoff(t *testing.T) {
	srv, st, _, _ := certTestServer(t)
	p, env, a, d := seedDomain(t, st, "app.example.org")
	state := store.CertificateState{CertStatus: "failed", CertRetryAt: time.Now().Add(time.Hour).Unix(), CertFailures: 3, CertExpiresAt: time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)}
	if err := st.SaveDomainCertificate(d, state); err != nil {
		t.Fatal(err)
	}
	srv.certs.sweep(t.Context())
	if len(srv.certs.jobs) != 0 {
		t.Fatal("attempted early automatic retry")
	}
	if err := srv.retryDomain(p, env, a, d.Hostname); err != nil {
		t.Fatal(err)
	}
	if len(srv.certs.jobs) != 1 {
		t.Fatal("missing manual retry")
	}
	list, err := st.ListDomains(a.ID)
	if err != nil || len(list) != 1 || list[0].CertRetryAt != 0 || list[0].CertFailures != 0 || list[0].CertExpiresAt != state.CertExpiresAt {
		t.Fatalf("manual retry state %+v %v", list, err)
	}
}

func TestShortLivedCertificateAvoidsImmediateRepeatOrder(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cert := issuedCertificate(now, now.Add(6*24*time.Hour))
	if renewalDue(cert, now.Add(5*time.Minute)) || !renewalDue(cert, now.Add(4*24*time.Hour)) {
		t.Fatalf("wrong short-lived renewal schedule: %+v", cert)
	}
	normal := issuedCertificate(now, now.Add(90*24*time.Hour))
	if renewalDue(normal, now.Add(59*24*time.Hour)) || !renewalDue(normal, now.Add(61*24*time.Hour)) {
		t.Fatalf("wrong regular renewal schedule: %+v", normal)
	}
}
