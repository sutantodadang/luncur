package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sutantodadang/luncur/internal/acme"
	"github.com/sutantodadang/luncur/internal/dns"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

const acmeAccountSecret = "luncur-acme-account"
const challengeIngress = "luncur-acme"

type certJob struct {
	p   store.Project
	env store.Environment
	a   store.App
	d   store.Domain

	// panelHost, when non-empty, diverts issue() to issuePanel: this job is
	// luncur's own panel custom domain, not an app's, so p/a/d are unset.
	panelHost string
}

// certManager drives builtin-provider cert issuance and renewal.
type certManager struct {
	s            *server
	directoryURL string
	challenges   *acme.Challenges

	jobs          chan certJob
	now           func() time.Time
	httpTransport http.RoundTripper
	panelMu       sync.Mutex

	// lookupTXT overrides the DNS-01 solver's propagation lookup; nil =
	// the solver's default authoritative-NS query. Tests inject an
	// instant one.
	lookupTXT func(ctx context.Context, fqdn string) ([]string, error)

	mu           sync.Mutex
	pendingHosts map[string]bool // hosts currently in the challenge Ingress
}

// newDNS01Solver builds the dns-01 solver for one issuance.
func (m *certManager) newDNS01Solver(prov dns.Provider) *acme.DNS01Solver {
	return &acme.DNS01Solver{Provider: prov, LookupTXT: m.lookupTXT}
}

func newCertManager(s *server, directoryURL string) *certManager {
	if directoryURL == "" {
		if v, err := s.st.GetSetting("acme_directory"); err == nil && v != "" {
			directoryURL = v
		} else {
			directoryURL = acme.LetsEncryptDirectory
		}
	}
	return &certManager{
		s: s, directoryURL: directoryURL,
		challenges:   acme.NewChallenges(),
		now:          time.Now,
		jobs:         make(chan certJob, 64),
		pendingHosts: map[string]bool{},
	}
}

func (m *certManager) Challenges() http.Handler { return m.challenges }

// Kick enqueues issuance for a domain; drops silently when the queue is
// full (the renewal sweep will pick it up again).
func (m *certManager) Kick(p store.Project, env store.Environment, a store.App, d store.Domain) {
	select {
	case m.jobs <- certJob{p: p, env: env, a: a, d: d}:
	default:
	}
}

// KickPanel enqueues issuance for luncur's own panel custom domain; same
// drop-if-full semantics as Kick (the next sweep will retry).
func (m *certManager) KickPanel(host string) {
	select {
	case m.jobs <- certJob{panelHost: host}:
	default:
	}
}

// Run processes issuance jobs and sweeps every five minutes for renewals until ctx ends.
func (m *certManager) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	m.sweep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-m.jobs:
			m.issue(ctx, j)
		case <-tick.C:
			m.sweep(ctx)
		}
	}
}

// An issuance attempt can fail while a previously issued Secret remains valid.
func hasBuiltinTLS(c store.CertificateState) bool {
	if c.CertStatus == "external" {
		return false
	}
	if c.CertStatus == "issued" && c.CertExpiresAt == "" {
		return true
	}
	expiry, err := time.Parse(time.RFC3339, c.CertExpiresAt)
	return err == nil && time.Now().Before(expiry)
}

func renewalDue(c store.CertificateState, now time.Time) bool {
	switch c.CertStatus {
	case "none", "pending", "failed":
		return c.CertRetryAt <= now.Unix()
	case "issued":
		expiry, err := time.Parse(time.RFC3339, c.CertExpiresAt)
		return err == nil && c.CertRetryAt <= now.Unix() && acme.NeedsRenewal(expiry, now)
	}
	return false
}

func (m *certManager) sweep(ctx context.Context) {
	domains, err := m.s.st.AllDomains()
	if err != nil {
		log.Printf("cert sweep: %v", err)
		return
	}
	provider := m.s.certProviderName()
	now := m.now()
	for _, d := range domains {
		if provider == "cert-manager" && d.CertStatus == "external" {
			m.readbackExpiry(ctx, d)
			continue
		}
		if provider != "builtin" || !renewalDue(d.CertificateState, now) {
			continue
		}
		p, env, a, err := m.s.projectAppForDomain(d)
		if err != nil {
			log.Printf("cert sweep domain %s: %v", d.Hostname, err)
			continue
		}
		if !a.Ejected && !a.Internal {
			m.Kick(p, env, a, d)
		}
	}
	if provider == "builtin" {
		host, state, err := m.s.st.PanelCertificate()
		if err != nil {
			log.Printf("panel cert sweep: %v", err)
			return
		}
		if host != "" && renewalDue(state, now) {
			m.KickPanel(host)
		}
	}
}

// Reload the state at dequeue time. A startup sweep and an explicit retry
// can both queue the same host before the first issuance completes.
func (m *certManager) issue(ctx context.Context, j certJob) {
	if m.s.kube == nil || m.s.certProviderName() != "builtin" || ctx.Err() != nil {
		return
	}
	if j.panelHost != "" {
		m.issuePanel(ctx, j.panelHost)
		return
	}
	domains, err := m.s.st.ListDomains(j.a.ID)
	if err != nil {
		log.Printf("load certificate job: %v", err)
		return
	}
	for _, d := range domains {
		if d.ID != j.d.ID || d.Hostname != j.d.Hostname || !renewalDue(d.CertificateState, m.now()) {
			continue
		}
		p, env, a, err := m.s.projectAppForDomain(d)
		if err != nil || a.Ejected || a.Internal {
			return
		}
		m.renew(ctx, certJob{p: p, env: env, a: a, d: d}, d.CertificateState)
		return
	}
}

func (m *certManager) issuePanel(ctx context.Context, host string) {
	current, c, err := m.s.st.PanelCertificate()
	if err != nil {
		log.Printf("load panel certificate: %v", err)
		return
	}
	if host == "" || current != host || (c.CertStatus != "" && !renewalDue(c, m.now())) {
		return
	}
	m.renew(ctx, certJob{panelHost: host}, c)
}

func (m *certManager) saveCertificate(j certJob, c store.CertificateState) error {
	if j.panelHost != "" {
		return m.s.st.SavePanelCertificate(j.panelHost, c)
	}
	return m.s.st.SaveDomainCertificate(j.d, c)
}

// Both the panel and app domains use the same ACME lifecycle and backoff.
func (m *certManager) renew(ctx context.Context, j certJob, state store.CertificateState) {
	host, ns, name := j.d.Hostname, j.env.Namespace, certSecretName(j.a.Name, j.d.Hostname)
	event := notifyEvent{Project: j.p.Name, App: j.a.Name, URL: host}
	if j.panelHost != "" {
		host, ns, name = j.panelHost, m.s.systemNamespace, panelTLSSecret
		event = notifyEvent{Project: "system", App: "panel", URL: host}
	}
	// Older failed app renewals cleared the expiry even if the Secret was
	// still usable. Recover only a leaf for the same hostname.
	if state.CertExpiresAt == "" && (state.CertStatus == "failed" || state.CertStatus == "pending") {
		state.CertExpiresAt = m.secretExpiry(ctx, ns, name, host)
	}
	state.CertStatus = "pending"
	state.CertError = ""
	if err := m.saveCertificate(j, state); err != nil {
		log.Printf("mark cert pending %s: %v", host, err)
		return
	}

	cert, key, expires, err := m.requestCertificate(ctx, host)
	if ctx.Err() != nil || m.s.certProviderName() != "builtin" {
		return
	}
	if err == nil {
		err = m.installCertificate(ctx, j, ns, name, cert, key)
	}
	if err != nil {
		state.CertStatus = "failed"
		state.CertError = err.Error()
		// 15m, 30m, 1h, 2h, 4h, 8h, then at most twice per day.
		delay := min(15*time.Minute<<min(max(state.CertFailures, 0), 6), 12*time.Hour)
		state.CertFailures++
		next := m.now().Add(delay).UTC()
		state.CertRetryAt = next.Unix()
		if e := m.saveCertificate(j, state); e != nil {
			log.Printf("record cert failure %s: %v", host, e)
			return
		}
		event.Event = "cert_failed"
		event.Err = fmt.Sprintf("%v (next retry %s)", err, next.Format(time.RFC3339))
		if state.CertExpiresAt != "" {
			event.Err = fmt.Sprintf("%s (certificate expiry %s)", event.Err, state.CertExpiresAt)
		}
		log.Printf("cert %s: %s", host, event.Err)
		m.s.notify(event)
		return
	}
	issued := issuedCertificate(m.now(), expires)
	if err := m.saveCertificate(j, issued); err != nil {
		log.Printf("record cert %s: %v", host, err)
		return
	}

	if j.panelHost != "" {
		err = m.s.applyPanelIngress(ctx)
	} else {
		p, env, a, lookupErr := m.s.projectAppForDomain(j.d)
		if lookupErr != nil {
			err = lookupErr
		} else {
			err = m.s.syncApp(ctx, p, env, a)
		}
	}
	if err != nil {
		log.Printf("sync after cert %s: %v", host, err)
	}
	log.Printf("cert issued for %s (expires %s)", host, issued.CertExpiresAt)
	event.Event = "cert_issued"
	m.s.notify(event)
}

func issuedCertificate(now, expires time.Time) store.CertificateState {
	issued := store.CertificateState{CertStatus: "issued", CertExpiresAt: expires.UTC().Format(time.RFC3339)}
	// A short-lived certificate can already be inside the 30-day window.
	// Wait until two thirds of its remaining lifetime have elapsed.
	if acme.NeedsRenewal(expires, now) && expires.After(now) {
		issued.CertRetryAt = now.Add(expires.Sub(now) * 2 / 3).Unix()
	}
	return issued
}

func (m *certManager) requestCertificate(ctx context.Context, host string) ([]byte, []byte, time.Time, error) {
	key, err := m.accountKey(ctx)
	if err != nil {
		return nil, nil, time.Time{}, fmt.Errorf("acme account key: %w", err)
	}
	var solver acme.Solver
	if strings.HasPrefix(host, "*.") || m.s.dnsProviderName() != "none" {
		prov, err := m.s.dnsProvider()
		if err != nil {
			return nil, nil, time.Time{}, fmt.Errorf("dns provider: %w", err)
		}
		solver = m.newDNS01Solver(prov)
	} else {
		// Apply can fail after creating the route. Clean up even on partial setup
		// or shutdown, with a separate bounded context.
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if err := m.setChallengeHost(cleanup, host, false); err != nil {
				log.Printf("remove challenge host %s: %v", host, err)
			}
		}()
		if err := m.setChallengeHost(ctx, host, true); err != nil {
			return nil, nil, time.Time{}, fmt.Errorf("challenge ingress: %w", err)
		}
		solver = acme.HTTP01Solver{Challenges: m.challenges, Transport: m.httpTransport}
	}
	email, _ := m.s.st.GetSetting("acme_email")
	iss := acme.Issuer{DirectoryURL: m.directoryURL, AccountKey: key, Email: email, Solver: solver}
	ictx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return iss.Issue(ictx, host)
}

func (m *certManager) installCertificate(ctx context.Context, j certJob, ns, name string, cert, key []byte) error {
	// Panel domains share a single Secret. A slow issuance for a removed
	// hostname must never overwrite the new host's certificate.
	if j.panelHost != "" {
		m.panelMu.Lock()
		defer m.panelMu.Unlock()
		current, err := m.s.st.GetSetting("panel_domain")
		if err != nil {
			return err
		}
		if current != j.panelHost {
			return store.ErrNotFound
		}
	} else {
		domains, err := m.s.st.ListDomains(j.a.ID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(domains, func(d store.Domain) bool { return d.ID == j.d.ID && d.Hostname == j.d.Hostname }) {
			return store.ErrNotFound
		}
	}
	secJSON, err := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{
			"name": name, "namespace": ns,
			"labels": map[string]string{"app.kubernetes.io/managed-by": "luncur"},
		},
		"type":       "kubernetes.io/tls",
		"stringData": map[string]string{"tls.crt": string(cert), "tls.key": string(key)},
	})
	if err != nil {
		return err
	}
	if err := m.s.kube.Apply(ctx, ns, []render.Object{{Kind: "Secret", JSON: secJSON}}); err != nil {
		return fmt.Errorf("apply tls secret: %w", err)
	}
	return nil
}

// readbackExpiry fills cert_expires_at for cert-manager-managed domains by
// parsing the leaf cert out of the TLS Secret cert-manager maintains.
func (m *certManager) readbackExpiry(ctx context.Context, d store.Domain) {
	if m.s.kube == nil {
		return
	}
	_, env, a, err := m.s.projectAppForDomain(d)
	if err != nil {
		return
	}
	exp := m.secretExpiry(ctx, env.Namespace, certSecretName(a.Name, d.Hostname), "")
	if exp != "" && exp != d.CertExpiresAt {
		if err := m.s.st.SetDomainCert(d.ID, "external", "", exp); err != nil {
			log.Printf("cert expiry readback %s: %v", d.Hostname, err)
		}
	}
}

func (m *certManager) secretExpiry(ctx context.Context, namespace, name, host string) string {
	data, err := m.s.kube.GetSecretData(ctx, namespace, name)
	if err != nil || data == nil {
		return ""
	}
	blk, _ := pem.Decode(data["tls.crt"])
	if blk == nil {
		return ""
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return ""
	}
	if host != "" && (cert.VerifyHostname(host) != nil || m.now().Before(cert.NotBefore)) {
		return ""
	}
	return cert.NotAfter.UTC().Format(time.RFC3339)
}

// accountKey loads the ACME account key from the luncur-acme-account
// Secret in the system namespace, generating and persisting one if absent.
func (m *certManager) accountKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	data, err := m.s.kube.GetSecretData(ctx, m.s.systemNamespace, acmeAccountSecret)
	if err != nil {
		return nil, err
	}
	if pemBytes, ok := data["key.pem"]; ok {
		return acme.DecodeAccountKey(pemBytes)
	}
	key, err := acme.GenerateAccountKey()
	if err != nil {
		return nil, err
	}
	pemBytes, err := acme.EncodeAccountKey(key)
	if err != nil {
		return nil, err
	}
	secJSON, err := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{
			"name": acmeAccountSecret, "namespace": m.s.systemNamespace,
			"labels": map[string]string{"app.kubernetes.io/managed-by": "luncur"},
		},
		"type":       "Opaque",
		"stringData": map[string]string{"key.pem": string(pemBytes)},
	})
	if err != nil {
		return nil, err
	}
	if err := m.s.kube.Apply(ctx, m.s.systemNamespace, []render.Object{{Kind: "Secret", JSON: secJSON}}); err != nil {
		return nil, err
	}
	return key, nil
}

// setChallengeHost adds/removes a host on the luncur-acme Ingress in
// luncur-system, which routes ONLY the ACME challenge path to luncur.
// Traefik merges same-host rules across namespaces; the longer challenge
// path wins over the app's "/" rule during validation.
func (m *certManager) setChallengeHost(ctx context.Context, host string, present bool) error {
	m.mu.Lock()
	if present {
		m.pendingHosts[host] = true
	} else {
		delete(m.pendingHosts, host)
	}
	hosts := make([]string, 0, len(m.pendingHosts))
	for h := range m.pendingHosts {
		hosts = append(hosts, h)
	}
	m.mu.Unlock()
	sort.Strings(hosts)
	if m.s.usesSeimbangGateway() && len(hosts) == 0 {
		return m.s.kube.DeleteGatewayObjects(ctx, m.s.systemNamespace, challengeIngress)
	}

	rules := make([]map[string]any, 0, len(hosts))
	for _, h := range hosts {
		rules = append(rules, map[string]any{
			"host": h,
			"http": map[string]any{
				"paths": []map[string]any{{
					"path": acme.ChallengePath, "pathType": "Prefix",
					"backend": map[string]any{"service": map[string]any{
						"name": "luncur", "port": map[string]any{"number": int64(80)},
					}},
				}},
			},
		})
	}
	ing := map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "Ingress",
		"metadata": map[string]any{
			"name": challengeIngress, "namespace": m.s.systemNamespace,
			"labels": map[string]string{"app.kubernetes.io/managed-by": "luncur"},
		},
		"spec": map[string]any{"rules": rules},
	}
	b, err := json.Marshal(ing)
	if err != nil {
		return err
	}
	objects, err := m.s.gatewayObjects([]render.Object{{Kind: "Ingress", JSON: b}})
	if err != nil {
		return err
	}
	return m.s.applyGatewayObjects(ctx, m.s.systemNamespace, objects)
}

// projectAppForDomain resolves the project + environment + app a domain row
// belongs to.
func (s *server) projectAppForDomain(d store.Domain) (store.Project, store.Environment, store.App, error) {
	a, err := s.st.GetAppByID(d.AppID)
	if err != nil {
		return store.Project{}, store.Environment{}, store.App{}, err
	}
	p, err := s.st.GetProjectByID(a.ProjectID)
	if err != nil {
		return store.Project{}, store.Environment{}, store.App{}, err
	}
	env, err := s.st.GetEnvironmentByID(a.EnvironmentID)
	if err != nil {
		return store.Project{}, store.Environment{}, store.App{}, err
	}
	return p, env, a, nil
}
