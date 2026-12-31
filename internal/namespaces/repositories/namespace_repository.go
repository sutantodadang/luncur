// Package repositories defines app/addon namespace lookup contracts.
package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/store"
)

type Repository interface {
	GetEnvironmentByID(ctx context.Context, id int64) (store.Environment, error)
	GetProjectByID(ctx context.Context, id int64) (store.Project, error)
}
