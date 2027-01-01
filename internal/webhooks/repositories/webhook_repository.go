// Package repositories defines app webhook persistence contracts.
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

type App struct {
	ID            int64
	Name          string
	SourceType    string
	GitBranch     string
	Ejected       bool
	WebhookSecret []byte
	EnvironmentID int64
}

type Deployment struct {
	ID     string
	Status string
}

type Repository interface {
	SetSecret(ctx context.Context, appID int64, sealed []byte) error
	GetProject(ctx context.Context, name string) (Project, error)
	GetApp(ctx context.Context, projectID int64, name string) (App, error)
	LatestDeployment(ctx context.Context, appID int64) (Deployment, error)
	RecordDelivery(ctx context.Context, key string) (bool, error)
}
