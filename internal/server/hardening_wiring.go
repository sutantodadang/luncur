package server

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/sutantodadang/luncur/internal/hardening/repositories"
	hardeningservices "github.com/sutantodadang/luncur/internal/hardening/services"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type hardeningState struct {
	priorityReady atomic.Bool
}

func (s *server) newHardeningService(st *store.Store, kc *kube.Client) hardeningservices.Service {
	return hardeningservices.NewService(hardeningservices.Dependencies{
		Repository:        repositories.NewStoreHardeningRepository(st, kc),
		KubeAvailable:     func() bool { return s.kube != nil },
		ParseCPU:          parseCPUMilli,
		ParseMemory:       parseMemoryMB,
		PriorityReady:     func() bool { return s.hardening.priorityReady.Load() },
		MarkPriorityReady: func() { s.hardening.priorityReady.Store(true) },
	})
}

func (s *server) hardeningService() hardeningservices.Service {
	if s.hardeningSvc == nil {
		s.hardeningSvc = s.newHardeningService(s.st, s.kube)
	}
	return s.hardeningSvc
}

func (s *server) settingOr(key, def string) string {
	return s.hardeningService().SettingOr(context.Background(), key, def)
}

func (s *server) workloadDefaults() (cpu, mem int64) {
	return s.hardeningService().WorkloadDefaults(context.Background())
}

func (s *server) supportsPreStopSleep() bool {
	return s.hardeningService().SupportsPreStopSleep()
}

func (s *server) priorityClassFor(kind string) string {
	return s.hardeningService().PriorityClassFor(kind)
}

func (s *server) hardenInput(in *render.Input, a store.App) {
	s.hardeningService().HardenInput(context.Background(), in, hardeningservices.App{ID: a.ID, Kind: a.Kind})
}

func (s *server) ensurePriorityClasses(ctx context.Context) {
	s.hardeningService().EnsurePriorityClasses(ctx)
}

func (s *server) gpuPendingGrace() time.Duration {
	return s.hardeningService().GPUPendingGrace(context.Background())
}

func withPriority(o render.Object, class string) render.Object {
	return hardeningservices.WithPriority(o, class)
}

func (s *server) batchPriority() string {
	return s.hardeningService().BatchPriority()
}

func (s *server) systemPriority() string {
	return s.hardeningService().SystemPriority()
}
