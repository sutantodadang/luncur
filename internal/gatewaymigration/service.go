package gatewaymigration

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/up"
)

type Runtime interface {
	InventoryReader
	GatewayMigrationCreateNamespace(context.Context, string) error
	GatewayMigrationDeleteNamespace(context.Context, string) error
	EnsureSeimbangSecretAccess(context.Context, string) error
	Apply(context.Context, string, []render.Object) error
	DeleteGatewayObjects(context.Context, string, string) error
	DeleteObject(context.Context, string, string, string) error
	GatewayMigrationSetTraefikServiceType(context.Context, string) error
	GatewayMigrationRestoreTraefikHelmChartConfig(context.Context, json.RawMessage, bool) error
	GatewayMigrationWaitTraefikServiceType(context.Context, string, time.Duration) error
	GatewayMigrationWaitServiceLB(context.Context, string, string, bool, time.Duration) error
	GatewayMigrationWaitGatewayClass(context.Context, string, time.Duration) error
	GatewayMigrationWaitGateway(context.Context, string, string, time.Duration) error
	WaitHTTPRoute(context.Context, string, string, time.Duration) error
	GatewayMigrationSetLuncurProvider(context.Context, string) error
	GatewayMigrationWaitDeployment(context.Context, string, string, time.Duration) error
}

type Installer interface {
	Install(serviceType string) error
	Uninstall() error
}

type ProbeFunc func(context.Context, string, ProbeTarget) (int, error)

type Service struct {
	Cluster          Runtime
	Installer        Installer
	Probe            ProbeFunc
	Image            string
	Poll             time.Duration
	ProbeTimeout     time.Duration // maximum wait for all routes to match their baselines
	MigrationTimeout time.Duration // maximum time for migration staging and cutover
	RollbackTimeout  time.Duration // maximum time for rollback Kubernetes operations
}

const defaultProbeTimeout = 30 * time.Second
const defaultMigrationTimeout = 10 * time.Minute
const defaultRollbackTimeout = 8 * time.Minute

func (s *Service) Migrate(ctx context.Context, stateDir string) error {
	if s.Cluster == nil || s.Installer == nil {
		return fmt.Errorf("gateway migration runtime and installer are required")
	}
	timeout := s.MigrationTimeout
	if timeout <= 0 {
		timeout = defaultMigrationTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if s.Probe == nil {
		s.Probe = ProbeHTTP
	}
	if s.Poll <= 0 {
		s.Poll = time.Second
	}
	inventory, err := ReadInventory(ctx, s.Cluster, s.Image)
	if err != nil {
		return err
	}
	plan := BuildPlan(inventory)
	if len(plan.Blockers) != 0 {
		return fmt.Errorf("migration preflight failed: %v", plan.Blockers)
	}
	if _, err := os.Lstat(filepath.Join(stateDir, snapshotFileName)); err == nil {
		return fmt.Errorf("migration snapshot already exists in %s; rollback or choose a new state directory", stateDir)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect migration state directory: %w", err)
	}
	statuses, err := s.probeAll(ctx, plan.PublicAddress, plan.Probes)
	if err != nil {
		return fmt.Errorf("capture Traefik baseline before changes: %w", err)
	}
	snapshot, err := makeSnapshot(inventory, plan)
	if err != nil {
		return err
	}
	for target, status := range statuses {
		snapshot.ProbeBaseline = append(snapshot.ProbeBaseline, ProbeStatus{Target: target, Status: status})
	}
	if err := SaveSnapshot(stateDir, snapshot); err != nil {
		return fmt.Errorf("save rollback snapshot before changes: %w", err)
	}
	rollbackOnError := func(cause error) error {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), s.rollbackTimeout())
		defer cancel()
		if rollbackErr := s.Rollback(rollbackCtx, stateDir); rollbackErr != nil {
			return fmt.Errorf("%w; automatic rollback failed: %v; run `luncur gateway rollback --state-dir %s`", cause, rollbackErr, stateDir)
		}
		return fmt.Errorf("%w; automatic rollback completed", cause)
	}
	if err := s.Cluster.GatewayMigrationCreateNamespace(ctx, snapshot.MigrationID); err != nil {
		return rollbackOnError(fmt.Errorf("create Seimbang namespace: %w", err))
	}
	if err := SaveSnapshot(stateDir, snapshot); err != nil {
		return rollbackOnError(fmt.Errorf("record migration-owned Seimbang namespace: %w", err))
	}
	fallback, err := up.SeimbangFallbackTLSObject()
	if err != nil {
		return rollbackOnError(fmt.Errorf("create fallback TLS certificate: %w", err))
	}
	if err := s.Cluster.Apply(ctx, "seimbang-system", []render.Object{fallback}); err != nil {
		return rollbackOnError(fmt.Errorf("apply Seimbang fallback TLS Secret: %w", err))
	}
	if err := s.Installer.Install("ClusterIP"); err != nil {
		return rollbackOnError(fmt.Errorf("stage Seimbang ClusterIP service: %w", err))
	}
	if err := s.Cluster.GatewayMigrationWaitGatewayClass(ctx, "seimbang", s.Poll); err != nil {
		return rollbackOnError(err)
	}
	for _, ingress := range plan.Ingresses {
		if len(ingress.TLSSecrets) != 0 {
			if err := s.Cluster.EnsureSeimbangSecretAccess(ctx, ingress.Resource.Namespace); err != nil {
				return rollbackOnError(fmt.Errorf("grant Seimbang TLS Secret access in %s: %w", ingress.Resource.Namespace, err))
			}
			snapshot.CreatedResources = append(snapshot.CreatedResources,
				ResourceRef{Kind: "Role", Namespace: ingress.Resource.Namespace, Name: "seimbang-secret-reader"},
				ResourceRef{Kind: "RoleBinding", Namespace: ingress.Resource.Namespace, Name: "seimbang-secret-reader"},
			)
			if err := SaveSnapshot(stateDir, snapshot); err != nil {
				return rollbackOnError(fmt.Errorf("record migration TLS access resources: %w", err))
			}
		}
		if err := s.Cluster.Apply(ctx, ingress.Resource.Namespace, ingress.Objects); err != nil {
			return rollbackOnError(fmt.Errorf("stage %s: %w", ingress.Resource, err))
		}
		if err := s.Cluster.GatewayMigrationWaitGateway(ctx, ingress.Resource.Namespace, ingress.Resource.Name, s.Poll); err != nil {
			return rollbackOnError(err)
		}
		if err := s.Cluster.WaitHTTPRoute(ctx, ingress.Resource.Namespace, ingress.Resource.Name, s.Poll); err != nil {
			return rollbackOnError(err)
		}
	}
	snapshot.Phase = PhaseStaged
	if err := SaveSnapshot(stateDir, snapshot); err != nil {
		return rollbackOnError(fmt.Errorf("record staged migration: %w", err))
	}
	if err := s.Cluster.GatewayMigrationSetTraefikServiceType(ctx, "ClusterIP"); err != nil {
		return rollbackOnError(fmt.Errorf("release Traefik public ports: %w", err))
	}
	if err := s.Cluster.GatewayMigrationWaitTraefikServiceType(ctx, "ClusterIP", s.Poll); err != nil {
		return rollbackOnError(err)
	}
	snapshot.Phase = PhaseCutover
	if err := SaveSnapshot(stateDir, snapshot); err != nil {
		return rollbackOnError(fmt.Errorf("record port cutover: %w", err))
	}
	if err := s.Installer.Install("LoadBalancer"); err != nil {
		return rollbackOnError(fmt.Errorf("assign public ports to Seimbang: %w", err))
	}
	if err := s.Cluster.GatewayMigrationWaitServiceLB(ctx, "kube-system", "seimbang-seimbang", true, s.Poll); err != nil {
		return rollbackOnError(err)
	}
	if err := s.Cluster.GatewayMigrationSetLuncurProvider(ctx, "seimbang"); err != nil {
		return rollbackOnError(fmt.Errorf("switch Luncur provider: %w", err))
	}
	if err := s.Cluster.GatewayMigrationWaitDeployment(ctx, "luncur-system", "luncur", s.Poll); err != nil {
		return rollbackOnError(fmt.Errorf("wait for Luncur after provider switch: %w", err))
	}
	if err := s.verifyStatuses(ctx, plan.PublicAddress, plan.Probes, statuses); err != nil {
		return rollbackOnError(fmt.Errorf("seimbang public route probe failed: %w", err))
	}
	snapshot.Phase = PhaseCommitted
	if err := SaveSnapshot(stateDir, snapshot); err != nil {
		return rollbackOnError(fmt.Errorf("record completed migration: %w", err))
	}
	return nil
}

func (s *Service) Rollback(ctx context.Context, stateDir string) error {
	ctx, cancel := context.WithTimeout(ctx, s.rollbackTimeout())
	defer cancel()
	if s.Poll <= 0 {
		s.Poll = time.Second
	}
	snapshot, err := LoadSnapshot(stateDir)
	if err != nil {
		return err
	}
	var failures []error
	if err := s.Installer.Uninstall(); err != nil {
		return fmt.Errorf("cannot safely restore Traefik while Seimbang may own public ports; uninstall Seimbang first: %w", err)
	}
	if err := s.Cluster.GatewayMigrationRestoreTraefikHelmChartConfig(ctx, snapshot.TraefikHelmConfig, snapshot.TraefikHelmConfig != nil); err != nil {
		return fmt.Errorf("restore Traefik HelmChartConfig: %w", err)
	}
	if err := s.Cluster.GatewayMigrationWaitTraefikServiceType(ctx, snapshot.TraefikServiceType, s.Poll); err != nil {
		return fmt.Errorf("wait for restored Traefik Service: %w", err)
	}
	if err := s.Cluster.GatewayMigrationSetLuncurProvider(ctx, "traefik"); err != nil {
		return fmt.Errorf("restore Luncur gateway provider: %w", err)
	}
	if err := s.Cluster.GatewayMigrationWaitDeployment(ctx, "luncur-system", "luncur", s.Poll); err != nil {
		return fmt.Errorf("wait for Luncur after Traefik restore: %w", err)
	}
	if s.Probe == nil {
		s.Probe = ProbeHTTP
	}
	baseline := make(map[ProbeTarget]int, len(snapshot.ProbeBaseline))
	for _, probe := range snapshot.ProbeBaseline {
		baseline[probe.Target] = probe.Status
	}
	if len(baseline) == 0 {
		return fmt.Errorf("snapshot has no saved Traefik probe baseline; verify public routes manually")
	}
	if err := s.verifyStatuses(ctx, snapshot.PublicAddress, probeTargets(baseline), baseline); err != nil {
		return fmt.Errorf("traefik rollback probe failed: %w", err)
	}
	for _, ref := range snapshot.SeimbangResources {
		if err := s.Cluster.DeleteGatewayObjects(ctx, ref.Namespace, ref.Name); err != nil {
			failures = append(failures, fmt.Errorf("remove %s: %w", ref, err))
		}
	}
	for _, ref := range snapshot.CreatedResources {
		if err := s.Cluster.DeleteObject(ctx, ref.Namespace, ref.Kind, ref.Name); err != nil {
			failures = append(failures, fmt.Errorf("remove migration-created %s: %w", ref, err))
		}
	}
	if err := s.Cluster.GatewayMigrationDeleteNamespace(ctx, snapshot.MigrationID); err != nil {
		failures = append(failures, fmt.Errorf("remove migration-created namespace seimbang-system: %w", err))
	}
	if len(failures) != 0 {
		return fmt.Errorf("rollback incomplete: %v", failures)
	}
	snapshot.Phase = PhaseRolledBack
	return SaveSnapshot(stateDir, snapshot)
}

func (s *Service) rollbackTimeout() time.Duration {
	if s.RollbackTimeout > 0 {
		return s.RollbackTimeout
	}
	return defaultRollbackTimeout
}

func makeSnapshot(inventory Inventory, plan Plan) (Snapshot, error) {
	snapshot := Snapshot{
		Version: 1, Phase: PhasePrepared, CreatedAt: time.Now().UTC(),
		MigrationID:   fmt.Sprintf("%x", time.Now().UTC().UnixNano()),
		PublicAddress: inventory.PublicAddress, TraefikServiceType: inventory.TraefikServiceType,
		LuncurImage: inventory.LuncurImage, LuncurArgs: inventory.LuncurArgs, TraefikHelmConfig: inventory.TraefikHelmConfig,
	}
	if inventory.TraefikHelmConfigExists {
		snapshot.TraefikHelmConfig = inventory.TraefikHelmConfig
	}
	for _, ingress := range inventory.Ingresses {
		data, err := json.Marshal(ingress)
		if err != nil {
			return Snapshot{}, fmt.Errorf("snapshot Ingress %s/%s: %w", ingress.Namespace, ingress.Name, err)
		}
		snapshot.Ingresses = append(snapshot.Ingresses, data)
	}
	for _, ingress := range plan.Ingresses {
		snapshot.SeimbangResources = append(snapshot.SeimbangResources, ingress.Resource)
	}
	return snapshot, nil
}

func (s *Service) probeAll(ctx context.Context, address string, targets []ProbeTarget) (map[ProbeTarget]int, error) {
	statuses := make(map[ProbeTarget]int, len(targets))
	for _, target := range targets {
		status, err := s.Probe(ctx, address, target)
		if err != nil {
			return nil, fmt.Errorf("%s %s://%s%s: %w", target.Host, scheme(target.HTTPS), target.Host, target.Path, err)
		}
		statuses[target] = status
	}
	return statuses, nil
}

func (s *Service) verifyStatuses(ctx context.Context, address string, targets []ProbeTarget, baseline map[ProbeTarget]int) error {
	timeout := s.ProbeTimeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for _, target := range targets {
		poll := s.Poll
		if poll <= 0 {
			poll = time.Second
		}
		var status int
		var probeErr error
		for {
			status, probeErr = s.Probe(probeCtx, address, target)
			if probeErr == nil && status == baseline[target] {
				break
			}
			timer := time.NewTimer(poll)
			select {
			case <-probeCtx.Done():
				timer.Stop()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if probeErr != nil {
					return fmt.Errorf("%s %s probe failed after %s: %w", target.Host, target.Path, timeout, probeErr)
				}
				return fmt.Errorf("%s %s returned HTTP %d after %s; Traefik baseline was %d", target.Host, target.Path, status, timeout, baseline[target])
			case <-timer.C:
			}
		}
	}
	return nil
}

func probeTargets(statuses map[ProbeTarget]int) []ProbeTarget {
	targets := make([]ProbeTarget, 0, len(statuses))
	for target := range statuses {
		targets = append(targets, target)
	}
	return uniqueProbes(targets)
}

func ProbeHTTP(ctx context.Context, address string, target ProbeTarget) (int, error) {
	port := "80"
	if target.HTTPS {
		port = "443"
	}
	return probeHTTPPort(ctx, address, port, target)
}

func probeHTTPPort(ctx context.Context, address, port string, target ProbeTarget) (int, error) {
	protocol := "http"
	var tlsConfig *tls.Config
	if target.HTTPS {
		protocol = "https"
		tlsConfig = &tls.Config{ServerName: target.Host, MinVersion: tls.VersionTLS12}
	}
	if target.Path == "" {
		target.Path = "/"
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(address, port))
		},
		TLSClientConfig: tlsConfig,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, protocol+"://"+net.JoinHostPort(target.Host, port)+target.Path, nil)
	if err != nil {
		return 0, err
	}
	request.Host = target.Host
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func scheme(https bool) string {
	if https {
		return "https"
	}
	return "http"
}
