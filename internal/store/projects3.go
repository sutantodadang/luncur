package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/projects3/repositories"
	"github.com/sutantodadang/luncur/internal/projects3/services"
)

// ProjectS3 is a project's external S3 configuration; keys are sealed with
// the same sealer as env vars.
type ProjectS3 = repositories.ProjectS3

func (s *Store) projectS3Service() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// mapProjectS3Error preserves store's public error contract: missing rows
// stay ErrNotFound.
func mapProjectS3Error(err error) error {
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// SetProjectS3 upserts a project's external S3 configuration.
func (s *Store) SetProjectS3(c ProjectS3) error {
	return s.projectS3Service().SetProjectS3(context.Background(), c)
}

func (s *Store) GetProjectS3(projectID int64) (ProjectS3, error) {
	c, err := s.projectS3Service().GetProjectS3(context.Background(), projectID)
	return c, mapProjectS3Error(err)
}

func (s *Store) DeleteProjectS3(projectID int64) error {
	return mapProjectS3Error(s.projectS3Service().DeleteProjectS3(context.Background(), projectID))
}
