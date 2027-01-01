// Package repositories defines redeploy persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

type Project struct {
	ID         int64
	Name       string
	DefaultEnv string
}

type Environment struct {
	ID        int64
	Name      string
	Namespace string
}

type App struct {
	ID            int64
	Name          string
	EnvironmentID int64
	SourceType    string
	Ejected       bool
}

type Deployment struct {
	ID       string
	AppID    int64
	Seq      int64
	Status   string
	ImageRef string
}

type Repository interface {
	LatestDeployment(ctx context.Context, appID int64) (Deployment, error)
	CreateDeployment(ctx context.Context, appID int64, status, imageRef string, createdBy int64) (Deployment, error)
	GetEnvironmentByID(ctx context.Context, id int64) (Environment, error)
}
