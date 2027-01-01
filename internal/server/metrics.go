package server

import (
	"context"

	appmetricsservices "github.com/sutantodadang/luncur/internal/appmetrics/services"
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
