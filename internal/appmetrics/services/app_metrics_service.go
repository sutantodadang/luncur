// Package services contains app metrics aggregation and exposition policy.
package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutantodadang/luncur/internal/appmetrics/repositories"
)

type AppMetrics struct {
	Available       bool
	CPUMillicores   int64
	MemoryMiB       int64
	Pods            int
	ReadyReplicas   int64
	DesiredReplicas int64
	DeployCount     int64
}

type MetricsService interface {
	AppMetrics(ctx context.Context, namespace, appName string, appID int64) (AppMetrics, error)
	Scrape(ctx context.Context) (string, error)
}

type SecretReader interface {
	ReadSecret(key string) (string, error)
}

type AppMetricsService struct {
	data repositories.DataRepository
	kube repositories.KubeMetrics
}

func NewAppMetricsService(data repositories.DataRepository, kube repositories.KubeMetrics) *AppMetricsService {
	return &AppMetricsService{data: data, kube: kube}
}

func (s *AppMetricsService) AppMetrics(ctx context.Context, namespace, appName string, appID int64) (AppMetrics, error) {
	deploys, err := s.data.CountDeployments(ctx, appID)
	if err != nil {
		return AppMetrics{}, err
	}
	out := AppMetrics{DeployCount: deploys}
	if s.kube != nil {
		if m, ok := s.kube.AppMetrics(ctx, namespace, appName); ok {
			out.Available = true
			out.CPUMillicores = m.CPUMillicores
			out.MemoryMiB = m.MemoryMiB
			out.Pods = m.Pods
		}
		if ready, desired, err := s.kube.DeploymentStatus(ctx, namespace, appName); err == nil {
			out.ReadyReplicas = ready
			out.DesiredReplicas = desired
		}
	}
	return out, nil
}

func (s *AppMetricsService) Scrape(ctx context.Context) (string, error) {
	var b strings.Builder
	b.WriteString("# TYPE luncur_app_deploys_total counter\n")
	b.WriteString("# TYPE luncur_app_cpu_millicores gauge\n")
	b.WriteString("# TYPE luncur_app_memory_mib gauge\n")
	b.WriteString("# TYPE luncur_app_replicas_ready gauge\n")
	b.WriteString("# TYPE luncur_app_replicas_desired gauge\n")
	projects, err := s.data.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range projects {
		apps, err := s.data.ListApps(ctx, p.ID)
		if err != nil {
			continue
		}
		for _, a := range apps {
			env, err := s.data.EnvironmentByID(ctx, a.EnvironmentID)
			if err != nil {
				continue
			}
			m, err := s.AppMetrics(ctx, env.Namespace, a.Name, a.ID)
			if err != nil {
				continue
			}
			l := fmt.Sprintf(`{project=%q,app=%q}`, p.Name, a.Name)
			fmt.Fprintf(&b, "luncur_app_deploys_total%s %d\n", l, m.DeployCount)
			if m.Available {
				fmt.Fprintf(&b, "luncur_app_cpu_millicores%s %d\n", l, m.CPUMillicores)
				fmt.Fprintf(&b, "luncur_app_memory_mib%s %d\n", l, m.MemoryMiB)
			}
			fmt.Fprintf(&b, "luncur_app_replicas_ready%s %d\n", l, m.ReadyReplicas)
			fmt.Fprintf(&b, "luncur_app_replicas_desired%s %d\n", l, m.DesiredReplicas)
		}
	}
	return b.String(), nil
}
