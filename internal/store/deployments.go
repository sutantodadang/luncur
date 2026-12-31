package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/deployments/repositories"
	"github.com/sutantodadang/luncur/internal/deployments/services"
)

// Deployment is one deploy record. See internal/deployments/repositories.Deployment.
type Deployment = repositories.Deployment

func (s *Store) deploymentService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db), NewID)
}

// mapDeploymentError preserves store's public error contract: missing rows
// stay ErrNotFound.
func mapDeploymentError(err error) error {
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// CreateDeployment inserts a deployment row with a freshly generated opaque
// id. createdBy of 0 is stored as NULL (unattributed).
func (s *Store) CreateDeployment(appID int64, status, imageRef string, createdBy int64) (Deployment, error) {
	d, err := s.deploymentService().CreateDeployment(context.Background(), appID, status, imageRef, createdBy)
	return d, mapDeploymentError(err)
}

// CreateRollbackDeployment records a redeploy of an earlier deployment's
// image, preserving rolled_back_from lineage.
func (s *Store) CreateRollbackDeployment(appID int64, imageRef string, createdBy int64, rolledBackFrom string) (Deployment, error) {
	d, err := s.deploymentService().CreateRollbackDeployment(context.Background(), appID, imageRef, createdBy, rolledBackFrom)
	return d, mapDeploymentError(err)
}

func (s *Store) SetDeploymentStatus(id string, status string) error {
	return mapDeploymentError(s.deploymentService().SetStatus(context.Background(), id, status))
}

func (s *Store) SetDeploymentImage(id string, imageRef string) error {
	return mapDeploymentError(s.deploymentService().SetImage(context.Background(), id, imageRef))
}

func (s *Store) SetDeploymentLog(id string, logPath string) error {
	return mapDeploymentError(s.deploymentService().SetLog(context.Background(), id, logPath))
}

func (s *Store) GetDeployment(id string) (Deployment, error) {
	d, err := s.deploymentService().Get(context.Background(), id)
	return d, mapDeploymentError(err)
}

// LatestDeployment returns an app's most recently created deployment.
func (s *Store) LatestDeployment(appID int64) (Deployment, error) {
	d, err := s.deploymentService().Latest(context.Background(), appID)
	return d, mapDeploymentError(err)
}

// LatestLiveDeployment returns an app's most recent live deployment.
func (s *Store) LatestLiveDeployment(appID int64) (Deployment, error) {
	d, err := s.deploymentService().LatestLive(context.Background(), appID)
	return d, mapDeploymentError(err)
}

// CountDeployments returns an app's total deploy count.
func (s *Store) CountDeployments(appID int64) (int64, error) {
	return s.deploymentService().Count(context.Background(), appID)
}

// LatestStatusesForProject returns every app in projectID mapped to its
// latest deployment's status ("" when the app has no deployments).
func (s *Store) LatestStatusesForProject(projectID int64) (map[int64]string, error) {
	return s.deploymentService().LatestStatusesForProject(context.Background(), projectID)
}

// Ping verifies the database connection is reachable.
func (s *Store) Ping() error {
	var one int
	return s.db.QueryRow(`SELECT 1`).Scan(&one)
}

// StuckDeployments returns deployments still 'building' older than
// olderThanMin minutes, newest first.
func (s *Store) StuckDeployments(olderThanMin int) ([]Deployment, error) {
	out, err := s.deploymentService().Stuck(context.Background(), olderThanMin)
	return out, mapDeploymentError(err)
}

// UnfinishedDeployments returns deployments still in 'building' or
// 'deploying', oldest first.
func (s *Store) UnfinishedDeployments() ([]Deployment, error) {
	out, err := s.deploymentService().Unfinished(context.Background())
	return out, mapDeploymentError(err)
}

// ListDeployments returns an app's deploy history, newest first.
func (s *Store) ListDeployments(appID int64) ([]Deployment, error) {
	out, err := s.deploymentService().List(context.Background(), appID)
	return out, mapDeploymentError(err)
}
