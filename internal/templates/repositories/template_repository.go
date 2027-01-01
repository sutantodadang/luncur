// Package repositories defines persistence contracts for template installs.
package repositories

import (
	"context"
	"errors"
)

var (
	ErrSealerUnavailable = errors.New("sealer is not configured")
	ErrAppExists         = errors.New("an app with that name already exists")
)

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

type User struct {
	ID int64
}

type App struct {
	ID      int64
	Name    string
	Ejected bool
}

type Deployment struct {
	ID  string
	Seq int64
}

type Addon struct {
	ID    int64
	Type  string
	Name  string
	Creds Credentials
}

type Credentials struct {
	User     string
	Password string
	DB       string
	URL      string
}

type TemplateRepository interface {
	AppExists(ctx context.Context, envID int64, name string) (bool, error)
	CreateApp(ctx context.Context, envID int64, name string, port int) (App, error)
	SetHealthPath(ctx context.Context, appID int64, path string) error
	SetResources(ctx context.Context, appID int64, cpuMilli, memoryMB int64) error
	AddVolume(ctx context.Context, appID int64, name, path string, sizeGB int) error
	CreateDeployment(ctx context.Context, appID int64, image string, userID int64) (Deployment, error)
}
