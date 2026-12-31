// Package services contains deployment creation and query orchestration.
package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutantodadang/luncur/internal/deployments/repositories"
)

// maxIDInsertAttempts bounds insertion's retry-on-collision loop: a single
// retry is already astronomically more than the id space's collision odds
// warrant, but a loop keeps the intent explicit and easy to widen later.
const maxIDInsertAttempts = 2

type Service struct {
	repo  repositories.Repository
	newID func() string
}

func NewService(repo repositories.Repository, newID func() string) *Service {
	return &Service{repo: repo, newID: newID}
}

// isUniqueConstraintErr reports whether err looks like a SQLite UNIQUE
// constraint violation — the only failure mode CreateDeployment /
// CreateRollbackDeployment should retry a fresh id for; any other error
// (e.g. a bad app_id FK) should surface immediately.
func isUniqueConstraintErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// CreateDeployment inserts a deployment row with a freshly generated opaque
// id, retrying once with a new id on a collision. seq is assigned atomically
// as this app's next number (1, 2, 3, ...) via a subquery in the same INSERT.
func (s *Service) CreateDeployment(ctx context.Context, appID int64, status, imageRef string, createdBy int64) (repositories.Deployment, error) {
	var lastErr error
	for attempt := 0; attempt < maxIDInsertAttempts; attempt++ {
		p := repositories.CreateParams{
			ID:        s.newID(),
			AppID:     appID,
			Status:    status,
			ImageRef:  imageRef,
			CreatedBy: createdBy,
		}
		err := s.repo.Insert(ctx, p)
		if err == nil {
			return s.repo.Get(ctx, p.ID)
		}
		lastErr = err
		if !isUniqueConstraintErr(err) {
			break
		}
	}
	return repositories.Deployment{}, fmt.Errorf("insert deployment: %w", lastErr)
}

// CreateRollbackDeployment records a redeploy of an earlier deployment's
// image: status starts at "deploying" (no build phase) and rolled_back_from
// preserves the lineage for history displays.
func (s *Service) CreateRollbackDeployment(ctx context.Context, appID int64, imageRef string, createdBy int64, rolledBackFrom string) (repositories.Deployment, error) {
	var lastErr error
	for attempt := 0; attempt < maxIDInsertAttempts; attempt++ {
		p := repositories.CreateParams{
			ID:             s.newID(),
			AppID:          appID,
			ImageRef:       imageRef,
			CreatedBy:      createdBy,
			RolledBackFrom: rolledBackFrom,
		}
		err := s.repo.InsertRollback(ctx, p)
		if err == nil {
			return s.repo.Get(ctx, p.ID)
		}
		lastErr = err
		if !isUniqueConstraintErr(err) {
			break
		}
	}
	return repositories.Deployment{}, fmt.Errorf("insert rollback deployment: %w", lastErr)
}

func (s *Service) SetStatus(ctx context.Context, id, status string) error {
	return s.repo.SetStatus(ctx, id, status)
}

func (s *Service) SetImage(ctx context.Context, id, imageRef string) error {
	return s.repo.SetImage(ctx, id, imageRef)
}

func (s *Service) SetLog(ctx context.Context, id, logPath string) error {
	return s.repo.SetLog(ctx, id, logPath)
}

func (s *Service) Get(ctx context.Context, id string) (repositories.Deployment, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) Latest(ctx context.Context, appID int64) (repositories.Deployment, error) {
	return s.repo.Latest(ctx, appID)
}

func (s *Service) LatestLive(ctx context.Context, appID int64) (repositories.Deployment, error) {
	return s.repo.LatestLive(ctx, appID)
}

func (s *Service) Count(ctx context.Context, appID int64) (int64, error) {
	return s.repo.CountByApp(ctx, appID)
}

func (s *Service) LatestStatusesForProject(ctx context.Context, projectID int64) (map[int64]string, error) {
	return s.repo.LatestStatusesForProject(ctx, projectID)
}

func (s *Service) Stuck(ctx context.Context, olderThanMin int) ([]repositories.Deployment, error) {
	return s.repo.Stuck(ctx, olderThanMin)
}

func (s *Service) Unfinished(ctx context.Context) ([]repositories.Deployment, error) {
	return s.repo.Unfinished(ctx)
}

func (s *Service) List(ctx context.Context, appID int64) ([]repositories.Deployment, error) {
	return s.repo.ListByApp(ctx, appID)
}
