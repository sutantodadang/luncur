// Package repositories defines forward host and namespace lookup contracts.
package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type Repository interface {
	GetSetting(ctx context.Context, key string) (string, error)
	GetProject(ctx context.Context, name string) (store.Project, error)
	GetApp(ctx context.Context, projectID int64, name string) (store.App, error)
	GetEnvironmentByID(ctx context.Context, id int64) (store.Environment, error)
	GetProjectByID(ctx context.Context, id int64) (store.Project, error)
}
