package server

import (
	"fmt"
	"time"

	gpuwatchrepositories "github.com/sutantodadang/luncur/internal/gpuwatch/repositories"
	gpuwatchservices "github.com/sutantodadang/luncur/internal/gpuwatch/services"
)

func (s *server) newGPUWatchService() gpuwatchservices.Service {
	return gpuwatchservices.NewService(gpuwatchservices.Dependencies{
		Repository:    gpuwatchrepositories.NewStoreGPUWatchRepository(s.st, s.kube, s.gpuProvider),
		Namespace:     s.systemNamespace,
		Interval:      gpuWatchInterval,
		KubeAvailable: func() bool { return s.kube != nil },
		PendingGrace:  s.gpuPendingGrace,
		NotifyStuck: func(name string, grace time.Duration) {
			s.notify(notifyEvent{
				Event:   "app_unhealthy",
				Project: "gpu",
				App:     name,
				Err:     fmt.Sprintf("unschedulable for over %s — no node has the GPUs it requests; it no longer blocks idle VM destroys", grace),
			})
		},
	})
}
