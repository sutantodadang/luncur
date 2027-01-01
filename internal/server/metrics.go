package server

import (
	"context"

	appmetricsservices "github.com/sutantodadang/luncur/internal/appmetrics/services"
	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/store"
)

type appMetricsView = appmetricsservices.AppMetrics

// appMetricsData builds an app's metrics view through the metrics service.
func (s *server) appMetricsData(ctx context.Context, _ store.Project, env store.Environment, a store.App) (appMetricsView, error) {
	if s.appMetrics == nil {
		return appMetricsView{}, nil
	}
	return s.appMetrics.AppMetrics(ctx, env.Namespace, a.Name, a.ID)
}

func (s *server) nativeAppMetricsData(ctx context.Context, a store.App, st nativemigration.Status) (appMetricsView, error) {
	out := appMetricsView{}
	if n, err := s.st.CountDeployments(a.ID); err == nil {
		out.DeployCount = n
	} else {
		return out, err
	}
	if s.kube == nil {
		return out, nil
	}
	if m, ok := s.kube.AppMetricsBySelector(ctx, st.Namespace, "luncur.dev/application-uid="+st.UID); ok {
		out.Available = true
		out.CPUMillicores = m.CPUMilli
		out.MemoryMiB = m.MemoryMiB
		out.Pods = m.Pods
	}
	if ready, desired, err := s.kube.DeploymentStatus(ctx, st.Namespace, "native-"+st.Name); err == nil {
		out.ReadyReplicas = ready
		out.DesiredReplicas = desired
	}
	return out, nil
}
