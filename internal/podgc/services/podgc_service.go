// Package services contains failed pod and leaked run Service garbage collection orchestration.
package services

import (
	"context"
	"log"
	"time"

	"github.com/sutantodadang/luncur/internal/podgc/repositories"
)

type Dependencies struct {
	Repository repositories.Repository
	Logf       func(format string, args ...any)
}

type Service interface {
	Sweep(ctx context.Context)
	RunHourly(ctx context.Context)
}

type PodgcService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *PodgcService {
	if deps.Logf == nil {
		deps.Logf = log.Printf
	}
	return &PodgcService{deps: deps}
}

// Sweep visits every environment namespace and deletes ReplicaSet-owned Failed
// pods plus orphaned run Services. One failure is logged and does not stop the sweep.
func (s *PodgcService) Sweep(ctx context.Context) {
	projects, err := s.deps.Repository.ListProjects(ctx)
	if err != nil {
		s.deps.Logf("gc failed pods: list projects: %v", err)
		return
	}
	for _, p := range projects {
		envs, err := s.deps.Repository.ListEnvironments(ctx, p.ID)
		if err != nil {
			s.deps.Logf("gc failed pods: list environments for %s: %v", p.Name, err)
			continue
		}
		for _, env := range envs {
			n, err := s.deps.Repository.DeleteFailedPods(ctx, env.Namespace)
			if err != nil {
				s.deps.Logf("gc failed pods: %s/%s: %v", p.Name, env.Name, err)
				continue
			}
			if n > 0 {
				s.deps.Logf("gc failed pods: deleted %d dead pod(s) in %s", n, env.Namespace)
			}
			if n, err := s.deps.Repository.DeleteOrphanRunServices(ctx, env.Namespace); err != nil {
				s.deps.Logf("gc run services: %s/%s: %v", p.Name, env.Name, err)
			} else if n > 0 {
				s.deps.Logf("gc run services: deleted %d leaked run Service(s) in %s", n, env.Namespace)
			}
		}
	}
}

// RunHourly runs Sweep on an hourly ticker until ctx ends.
func (s *PodgcService) RunHourly(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Sweep(ctx)
		}
	}
}
