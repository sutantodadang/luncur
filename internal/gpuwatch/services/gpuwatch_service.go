// Package services contains GPU node watch and GPU idle-instance cleanup orchestration.
package services

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/sutantodadang/luncur/internal/gpuwatch/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

const IdleMinutesSetting = "gpu_idle_minutes"

type Dependencies struct {
	Repository    repositories.Repository
	Namespace     string
	Interval      time.Duration
	IdleInterval  time.Duration
	Now           func() time.Time
	Logf          func(format string, args ...any)
	KubeAvailable func() bool
	PendingGrace  func() time.Duration
	NotifyStuck   func(name string, grace time.Duration)
}

type Service interface {
	Watch(ctx context.Context)
	Tick(ctx context.Context)
	IdleLoop(ctx context.Context)
	IdleTick(ctx context.Context)
}

type GPUWatchService struct {
	deps          Dependencies
	ensured       bool
	idleSince     map[string]time.Time
	stuckReported map[string]bool
}

func NewService(deps Dependencies) *GPUWatchService {
	if deps.Interval <= 0 {
		deps.Interval = time.Minute
	}
	if deps.IdleInterval <= 0 {
		deps.IdleInterval = time.Minute
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Logf == nil {
		deps.Logf = log.Printf
	}
	return &GPUWatchService{deps: deps}
}

func (s *GPUWatchService) available() bool {
	if s.deps.Repository == nil {
		return false
	}
	return s.deps.KubeAvailable == nil || s.deps.KubeAvailable()
}

// Watch polls the cluster for GPU-labeled nodes and, when the first one
// appears, applies the nvidia RuntimeClass and the device plugin DaemonSet.
func (s *GPUWatchService) Watch(ctx context.Context) {
	if !s.available() {
		return
	}
	s.Tick(ctx)
	tick := time.NewTicker(s.deps.Interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Tick(ctx)
		}
	}
}

func (s *GPUWatchService) Tick(ctx context.Context) {
	if !s.available() || s.ensured {
		return
	}
	nodes, err := s.deps.Repository.ListNodes(ctx)
	if err != nil {
		return
	}
	hasGPU := false
	for _, n := range nodes {
		if n.GPU {
			hasGPU = true
			break
		}
	}
	if !hasGPU {
		return
	}
	objs, err := s.deps.Repository.RenderGPUObjects(s.deps.Namespace)
	if err != nil {
		s.deps.Logf("render gpu objects: %v", err)
		return
	}
	if err := s.deps.Repository.ApplyGPUObjects(ctx, s.deps.Namespace, objs); err != nil {
		s.deps.Logf("apply gpu device plugin: %v", err)
		return
	}
	s.deps.Logf("gpu node detected: applied nvidia RuntimeClass + device plugin DaemonSet")
	s.ensured = true
}

// IdleLoop destroys rented instances, per instance, after IdleMinutesSetting
// of no GPU pod scheduled on that instance's node.
func (s *GPUWatchService) IdleLoop(ctx context.Context) {
	tick := time.NewTicker(s.deps.IdleInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.IdleTick(ctx)
		}
	}
}

func (s *GPUWatchService) IdleTick(ctx context.Context) {
	if s.deps.Repository == nil {
		s.idleSince = nil
		return
	}
	mins := 0
	if v, err := s.deps.Repository.GetSetting(ctx, IdleMinutesSetting); err == nil {
		mins, _ = strconv.Atoi(v)
	}
	if mins <= 0 || !s.available() {
		s.idleSince = nil
		return
	}
	list, err := s.deps.Repository.ListGPUInstances(ctx)
	if err != nil {
		return
	}
	if len(list) == 0 {
		s.idleSince = nil
		return
	}
	grace := time.Duration(0)
	if s.deps.PendingGrace != nil {
		grace = s.deps.PendingGrace()
	}
	busy, stuck, err := s.deps.Repository.GPUBusyNodes(ctx, grace)
	if err != nil {
		s.deps.Logf("gpu idle check: %v", err)
		return
	}
	s.reportStuckGPUPods(stuck, grace)
	destroy, next := DecideIdleDestroys(list, busy, s.idleSince, s.deps.Now(), time.Duration(mins)*time.Minute)
	s.idleSince = next
	if len(destroy) == 0 {
		return
	}
	byLabel := make(map[string]store.GPUInstance, len(list))
	for _, g := range list {
		byLabel[g.Label] = g
	}
	for _, label := range destroy {
		g, ok := byLabel[label]
		if !ok {
			continue
		}
		if err := s.deps.Repository.DestroyGPUInstance(ctx, g); err != nil {
			s.deps.Logf("gpu idle destroy %s: %v", g.Label, err)
			continue
		}
		if err := s.deps.Repository.MarkGPUInstanceDestroyed(ctx, g.ID); err != nil {
			s.deps.Logf("gpu idle mark %s: %v", g.Label, err)
		}
		s.deps.Logf("gpu idle: destroyed %s after %dm without GPU pods", g.Label, mins)
	}
}

// DecideIdleDestroys returns labels to destroy and updated idle-since state.
// A Pending GPU pod with no NodeName yet freezes all destroys this tick
// (busy[""]) rather than tracking per-label state through scheduler churn.
func DecideIdleDestroys(instances []store.GPUInstance, busy map[string]bool, idleSince map[string]time.Time, now time.Time, window time.Duration) (destroy []string, next map[string]time.Time) {
	if busy[""] {
		return nil, idleSince
	}
	next = map[string]time.Time{}
	for _, g := range instances {
		if g.Status == "destroyed" {
			continue
		}
		label := g.Label
		if busy[label] {
			continue
		}
		since, ok := idleSince[label]
		if !ok {
			since = now
		}
		next[label] = since
		if now.Sub(since) >= window {
			destroy = append(destroy, label)
		}
	}
	return destroy, next
}

func (s *GPUWatchService) reportStuckGPUPods(stuck []string, grace time.Duration) {
	if s.stuckReported == nil {
		s.stuckReported = map[string]bool{}
	}
	seen := map[string]bool{}
	for _, name := range stuck {
		seen[name] = true
		if s.stuckReported[name] {
			continue
		}
		s.stuckReported[name] = true
		if s.deps.NotifyStuck != nil {
			s.deps.NotifyStuck(name, grace)
		}
	}
	for name := range s.stuckReported {
		if !seen[name] {
			delete(s.stuckReported, name)
		}
	}
}
