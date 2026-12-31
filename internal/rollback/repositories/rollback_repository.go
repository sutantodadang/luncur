// Package repositories defines rollback deployment persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

type Project struct {
	ID   int64
	Name string
}

type Environment struct {
	ID        int64
	Name      string
	Namespace string
}

type App struct {
	ID      int64
	Name    string
	Ejected bool
}

type Deployment struct {
	ID             string
	AppID          int64
	Seq            int64
	Status         string
	ImageRef       string
	RolledBackFrom string
}

type Repository interface {
	GetDeployment(ctx context.Context, id string) (Deployment, error)
	LatestDeployment(ctx context.Context, appID int64) (Deployment, error)
	ListDeployments(ctx context.Context, appID int64) ([]Deployment, error)
	CreateRollbackDeployment(ctx context.Context, appID int64, imageRef string, createdBy int64, rolledBackFrom string) (Deployment, error)
}
