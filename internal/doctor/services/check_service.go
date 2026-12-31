package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/doctor/repositories"
)

// doctorTimeout bounds each individual check so one slow dependency can't
// hang the whole sweep.
const doctorTimeout = 5 * time.Second

// CheckService runs all diagnostics in fixed order; a failing check never
// stops the others from running.
type CheckService struct {
	data     repositories.DataRepository
	kube     Kubernetes
	registry Registry
	now      func() time.Time
}

func NewCheckService(data repositories.DataRepository, kube Kubernetes, registry Registry) *CheckService {
	return &CheckService{data: data, kube: kube, registry: registry, now: time.Now}
}

func (s *CheckService) Run(ctx context.Context) []Check {
	return []Check{
		s.checkDatabase(ctx),
		s.checkKubernetes(ctx),
		s.checkRegistry(ctx),
		s.checkBuilds(ctx),
		s.checkIngress(ctx),
		s.checkCertificates(ctx),
		s.checkSMTP(ctx),
		s.checkNotifications(ctx),
		s.checkBackups(ctx),
	}
}

func (s *CheckService) checkDatabase(ctx context.Context) Check {
	if s.data == nil {
		return Check{Name: "database", Status: "fail", Detail: "database is not configured"}
	}
	if err := s.data.Ping(ctx); err != nil {
		return Check{Name: "database", Status: "fail", Detail: err.Error()}
	}
	return Check{Name: "database", Status: "ok", Detail: "reachable"}
}

func (s *CheckService) checkKubernetes(ctx context.Context) Check {
	if s.kube == nil {
		return Check{Name: "kubernetes", Status: "fail", Detail: "kubernetes is not configured"}
	}
	cctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	total, notReady, err := s.kube.NodesReady(cctx)
	if err != nil {
		return Check{Name: "kubernetes", Status: "fail", Detail: err.Error()}
	}
	if len(notReady) > 0 {
		return Check{Name: "kubernetes", Status: "fail",
			Detail: fmt.Sprintf("node %s not ready", strings.Join(notReady, ", "))}
	}
	return Check{Name: "kubernetes", Status: "ok",
		Detail: fmt.Sprintf("%d node(s) ready", total)}
}

func (s *CheckService) checkRegistry(ctx context.Context) Check {
	if s.registry == nil {
		return Check{Name: "registry", Status: "fail", Detail: "registry is not configured"}
	}
	cctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	repos, err := s.registry.Repositories(cctx)
	if err != nil {
		return Check{Name: "registry", Status: "fail", Detail: err.Error()}
	}
	return Check{Name: "registry", Status: "ok",
		Detail: fmt.Sprintf("%d repositories", len(repos))}
}

func (s *CheckService) checkBuilds(ctx context.Context) Check {
	if s.data == nil {
		return Check{Name: "builds", Status: "fail", Detail: "database is not configured"}
	}
	cctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	stuck, err := s.data.StuckDeployments(cctx, 30)
	if err != nil {
		return Check{Name: "builds", Status: "fail", Detail: err.Error()}
	}
	if len(stuck) == 0 {
		return Check{Name: "builds", Status: "ok", Detail: "no stuck builds"}
	}
	ids := make([]string, len(stuck))
	for i, d := range stuck {
		ids[i] = d.ID
	}
	return Check{Name: "builds", Status: "warn",
		Detail: fmt.Sprintf("deploy(s) %s building for >30m - builder job stuck or builder image missing",
			strings.Join(ids, ", "))}
}

func (s *CheckService) checkIngress(ctx context.Context) Check {
	if s.kube == nil {
		return Check{Name: "ingress", Status: "fail", Detail: "kubernetes is not configured"}
	}
	cctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	namespace, selector, provider := "kube-system", "app.kubernetes.io/name=traefik", "Traefik"
	if s.data != nil {
		if v, err := s.data.Setting(cctx, "gateway_provider"); err == nil && v == "seimbang" {
			namespace, selector, provider = "seimbang-system", "app.kubernetes.io/name=seimbang", "Seimbang"
		}
	}
	ready, total, err := s.kube.ReadyPods(cctx, namespace, selector)
	if err != nil {
		return Check{Name: "ingress", Status: "fail", Detail: err.Error()}
	}
	if ready == 0 {
		if total == 0 {
			return Check{Name: "ingress", Status: "fail", Detail: "no " + strings.ToLower(provider) + " pods found"}
		}
		return Check{Name: "ingress", Status: "fail",
			Detail: fmt.Sprintf("%d/%d %s pod(s) ready", ready, total, provider)}
	}
	return Check{Name: "ingress", Status: "ok",
		Detail: fmt.Sprintf("%d/%d %s pod(s) ready", ready, total, provider)}
}

func (s *CheckService) checkCertificates(ctx context.Context) Check {
	if s.data == nil {
		return Check{Name: "certificates", Status: "fail", Detail: "database is not configured"}
	}
	domains, err := s.data.Domains(ctx)
	if err != nil {
		return Check{Name: "certificates", Status: "fail", Detail: err.Error()}
	}
	host, panel, err := s.data.PanelCertificate(ctx)
	if err != nil {
		return Check{Name: "certificates", Status: "fail", Detail: err.Error()}
	}
	var warnings []string
	now := s.now()
	check := func(name, status, expires string) {
		expiry, err := time.Parse(time.RFC3339, expires)
		switch {
		case err == nil && !expiry.After(now):
			warnings = append(warnings, name+" expired "+expires)
		case err == nil && !expiry.After(now.Add(7*24*time.Hour)):
			warnings = append(warnings, name+" expires "+expires)
		case status == "failed":
			warnings = append(warnings, name+" failed")
		}
	}
	for _, d := range domains {
		check(d.Host, d.Status, d.ExpiresAt)
	}
	if host != "" {
		check(host, panel.Status, panel.ExpiresAt)
	}
	if len(warnings) > 0 {
		return Check{Name: "certificates", Status: "warn", Detail: strings.Join(warnings, ", ")}
	}
	if len(domains) == 0 && host == "" {
		return Check{Name: "certificates", Status: "ok", Detail: "no custom domains"}
	}
	count := len(domains)
	if host != "" {
		count++
	}
	return Check{Name: "certificates", Status: "ok", Detail: fmt.Sprintf("%d domain(s), none failing", count)}
}

func (s *CheckService) checkSMTP(ctx context.Context) Check {
	if s.data != nil {
		if _, err := s.data.Setting(ctx, "smtp_host"); err == nil {
			return Check{Name: "smtp", Status: "ok", Detail: "configured"}
		}
	}
	return Check{Name: "smtp", Status: "warn", Detail: "not configured - invite emails disabled"}
}

func (s *CheckService) checkNotifications(ctx context.Context) Check {
	if s.data != nil {
		if _, err := s.data.Setting(ctx, "notify_url"); err == nil {
			return Check{Name: "notifications", Status: "ok", Detail: "configured"}
		}
	}
	return Check{Name: "notifications", Status: "warn", Detail: "not configured"}
}

func (s *CheckService) checkBackups(ctx context.Context) Check {
	if s.data != nil {
		v, err := s.data.Setting(ctx, "backup_schedule")
		if err == nil && v == "daily" {
			return Check{Name: "backups", Status: "ok", Detail: "daily"}
		}
	}
	return Check{Name: "backups", Status: "warn", Detail: "scheduled backups off"}
}
