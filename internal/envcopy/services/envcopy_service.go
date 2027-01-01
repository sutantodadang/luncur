// Package services contains environment setup copy orchestration.
package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/sutantodadang/luncur/internal/envcopy/repositories"
)

var (
	ErrSourceEnvNotFound = errors.New("no such source environment")
	ErrTargetEnvNotFound = errors.New("no such target environment")
)

type Summary struct {
	AppsCreated  int      `json:"apps_created"`
	AppsUpdated  int      `json:"apps_updated"`
	AddonsCloned int      `json:"addons_cloned"`
	Warnings     []string `json:"warnings"`
}

type Dependencies struct {
	Repository  repositories.Repository
	CloneAddons func(ctx context.Context, source, target repositories.Environment) (int, []string)
}

type Service interface {
	CopyByName(ctx context.Context, projectID int64, source, target string) (Summary, error)
	CopyEnvs(ctx context.Context, source, target repositories.Environment) (Summary, error)
}

type CopyService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *CopyService {
	return &CopyService{deps: deps}
}

func (s *CopyService) CopyByName(ctx context.Context, projectID int64, sourceName, targetName string) (Summary, error) {
	source, err := s.deps.Repository.GetEnvironment(ctx, projectID, sourceName)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return Summary{}, ErrSourceEnvNotFound
		}
		return Summary{}, err
	}
	target, err := s.deps.Repository.GetEnvironment(ctx, projectID, targetName)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return Summary{}, ErrTargetEnvNotFound
		}
		return Summary{}, err
	}
	return s.CopyEnvs(ctx, source, target)
}

func (s *CopyService) CopyEnvs(ctx context.Context, source, target repositories.Environment) (Summary, error) {
	sum := Summary{Warnings: []string{}}
	apps, err := s.deps.Repository.ListAppsInEnv(ctx, source.ID)
	if err != nil {
		return sum, fmt.Errorf("list source apps: %w", err)
	}
	for _, src := range apps {
		tgt, err := s.deps.Repository.GetAppInEnv(ctx, target.ID, src.Name)
		created := false
		if errors.Is(err, repositories.ErrNotFound) {
			tgt, err = s.deps.Repository.CreateAppInEnv(ctx, target.ID, src.Name, src.Port, src.Kind, src.Schedule)
			created = true
		}
		if err != nil {
			return sum, fmt.Errorf("app %s: %w", src.Name, err)
		}
		if !created && (tgt.Kind != src.Kind || tgt.Port != src.Port || tgt.Schedule != src.Schedule) {
			sum.Warnings = append(sum.Warnings, fmt.Sprintf(
				"app %s: kind/port/schedule differ from source and are create-time-only; other config and vars copied", src.Name))
		}
		if err := s.applyAppSetup(ctx, tgt.ID, src); err != nil {
			return sum, fmt.Errorf("app %s: %w", src.Name, err)
		}
		if err := s.deps.Repository.CopyAppPolicy(ctx, src.ID, tgt.ID); err != nil {
			return sum, fmt.Errorf("app %s: copy rollout policy: %w", src.Name, err)
		}
		if created {
			sum.AppsCreated++
		} else {
			sum.AppsUpdated++
		}
	}
	if s.deps.CloneAddons != nil {
		cloned, warns := s.deps.CloneAddons(ctx, source, target)
		sum.AddonsCloned = cloned
		sum.Warnings = append(sum.Warnings, warns...)
	}
	return sum, nil
}

func (s *CopyService) applyAppSetup(ctx context.Context, appID int64, src repositories.App) error {
	if err := s.deps.Repository.SetReplicas(ctx, appID, src.Replicas); err != nil {
		return fmt.Errorf("set replicas: %w", err)
	}
	if err := s.deps.Repository.SetResources(ctx, appID, src.CPUMilli, src.MemoryMB); err != nil {
		return fmt.Errorf("set resources: %w", err)
	}
	if err := s.deps.Repository.SetHealthPath(ctx, appID, src.HealthPath); err != nil {
		return fmt.Errorf("set health path: %w", err)
	}
	if err := s.deps.Repository.SetInternal(ctx, appID, src.Internal); err != nil {
		return fmt.Errorf("set internal: %w", err)
	}
	if err := s.deps.Repository.SetGPU(ctx, appID, src.GPUCount); err != nil {
		return fmt.Errorf("set gpu: %w", err)
	}
	if err := s.deps.Repository.SetInjectS3(ctx, appID, src.InjectS3); err != nil {
		return fmt.Errorf("set inject s3: %w", err)
	}
	if src.SourceType == "git" {
		if err := s.deps.Repository.SetAppGitSource(ctx, appID, src.GitURL, src.GitBranch); err != nil {
			return fmt.Errorf("set git source: %w", err)
		}
	}
	vars, err := s.deps.Repository.ListEnv(ctx, src.ID)
	if err != nil {
		return fmt.Errorf("list source env vars: %w", err)
	}
	if err := s.deps.Repository.ReplaceEnv(ctx, appID, vars); err != nil {
		return fmt.Errorf("replace env vars: %w", err)
	}
	return nil
}
