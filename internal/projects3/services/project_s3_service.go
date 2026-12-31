// Package services contains project external S3 configuration validation and orchestration.
package services

import (
	"context"
	"fmt"

	"github.com/sutantodadang/luncur/internal/projects3/repositories"
)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// SetProjectS3 validates and upserts a project's external S3 configuration.
func (s *Service) SetProjectS3(ctx context.Context, c repositories.ProjectS3) error {
	if c.Endpoint == "" || c.Bucket == "" {
		return fmt.Errorf("endpoint and bucket are required")
	}
	if len(c.AccessKeyEnc) == 0 || len(c.SecretKeyEnc) == 0 {
		return fmt.Errorf("access key and secret key are required")
	}
	return s.repo.Save(ctx, c)
}

func (s *Service) GetProjectS3(ctx context.Context, projectID int64) (repositories.ProjectS3, error) {
	return s.repo.Get(ctx, projectID)
}

func (s *Service) DeleteProjectS3(ctx context.Context, projectID int64) error {
	return s.repo.Delete(ctx, projectID)
}
