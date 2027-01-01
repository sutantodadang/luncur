// Package services contains workload hardening defaults, priority classes and input policy.
package services

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/sutantodadang/luncur/internal/hardening/repositories"
	"github.com/sutantodadang/luncur/internal/render"
)

const (
	defaultCPURequest    = "50m"
	defaultMemoryRequest = "64Mi"
	preStopSleepSeconds  = 5
	revisionHistoryLimit = 5
)

type App struct {
	ID   int64
	Kind string
}

type Dependencies struct {
	Repository        repositories.Repository
	KubeAvailable     func() bool
	ParseCPU          func(string) (int64, error)
	ParseMemory       func(string) (int64, error)
	PriorityReady     func() bool
	MarkPriorityReady func()
}

type Service interface {
	SettingOr(ctx context.Context, key, def string) string
	WorkloadDefaults(ctx context.Context) (cpu, mem int64)
	SupportsPreStopSleep() bool
	PriorityClassFor(kind string) string
	HardenInput(ctx context.Context, in *render.Input, a App)
	EnsurePriorityClasses(ctx context.Context)
	GPUPendingGrace(ctx context.Context) time.Duration
	BatchPriority() string
	SystemPriority() string
}

type HardeningService struct {
	deps         Dependencies
	versionOnce  sync.Once
	preStopSleep bool
}

func NewService(deps Dependencies) *HardeningService {
	return &HardeningService{deps: deps}
}

func (s *HardeningService) SettingOr(ctx context.Context, key, def string) string {
	if v, err := s.deps.Repository.GetSetting(ctx, key); err == nil && v != "" {
		return v
	}
	return def
}

func (s *HardeningService) WorkloadDefaults(ctx context.Context) (cpu, mem int64) {
	cpu, err := s.deps.ParseCPU(s.SettingOr(ctx, "default_cpu_request", defaultCPURequest))
	if err != nil {
		cpu = 50
	}
	mem, err = s.deps.ParseMemory(s.SettingOr(ctx, "default_memory_request", defaultMemoryRequest))
	if err != nil {
		mem = 64
	}
	return cpu, mem
}

func (s *HardeningService) SupportsPreStopSleep() bool {
	s.versionOnce.Do(func() {
		s.preStopSleep = s.deps.Repository.ServerVersionAtLeast(1, 30)
	})
	return s.preStopSleep
}

func (s *HardeningService) priorityReady() bool {
	return s.deps.PriorityReady != nil && s.deps.PriorityReady()
}

func (s *HardeningService) PriorityClassFor(kind string) string {
	if !s.priorityReady() {
		return ""
	}
	switch kind {
	case "cron", "job":
		return render.PriorityClassBatch
	}
	return render.PriorityClassApp
}

func (s *HardeningService) HardenInput(ctx context.Context, in *render.Input, a App) {
	pol, _ := s.deps.Repository.GetAppPolicy(ctx, a.ID)
	in.DefaultCPUMilli, in.DefaultMemoryMB = s.WorkloadDefaults(ctx)
	in.TCPProbe = pol.Probe != "off"
	if s.deps.KubeAvailable != nil && s.deps.KubeAvailable() && s.SupportsPreStopSleep() {
		in.PreStopSleep = preStopSleepSeconds
	}
	in.ProgressDeadline = int32(pol.RolloutTimeout)
	in.RevisionHistory = revisionHistoryLimit
	in.Spread = true
	in.PriorityClass = s.PriorityClassFor(a.Kind)
	in.Security = pol.Security
}

func (s *HardeningService) EnsurePriorityClasses(ctx context.Context) {
	if s.deps.KubeAvailable == nil || !s.deps.KubeAvailable() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.deps.Repository.Apply(ctx, "", render.PriorityClasses()); err != nil {
		log.Printf("ensure priority classes (pods render without them): %v", err)
		return
	}
	if s.deps.MarkPriorityReady != nil {
		s.deps.MarkPriorityReady()
	}
}

func (s *HardeningService) GPUPendingGrace(ctx context.Context) time.Duration {
	n, err := strconv.Atoi(s.SettingOr(ctx, "gpu_pending_grace_minutes", "30"))
	if err != nil || n < 1 {
		n = 30
	}
	return time.Duration(n) * time.Minute
}

func (s *HardeningService) BatchPriority() string {
	if !s.priorityReady() {
		return ""
	}
	return render.PriorityClassBatch
}

func (s *HardeningService) SystemPriority() string {
	if !s.priorityReady() {
		return ""
	}
	return render.PriorityClassSystem
}

func WithPriority(o render.Object, class string) render.Object {
	if class == "" {
		return o
	}
	var path []string
	switch o.Kind {
	case "Job", "Deployment", "StatefulSet":
		path = []string{"spec", "template", "spec", "priorityClassName"}
	case "CronJob":
		path = []string{"spec", "jobTemplate", "spec", "template", "spec", "priorityClassName"}
	default:
		return o
	}
	var u map[string]any
	if err := json.Unmarshal(o.JSON, &u); err != nil {
		return o
	}
	if err := unstructured.SetNestedField(u, class, path...); err != nil {
		return o
	}
	b, err := json.Marshal(u)
	if err != nil {
		return o
	}
	return render.Object{Kind: o.Kind, JSON: b}
}
