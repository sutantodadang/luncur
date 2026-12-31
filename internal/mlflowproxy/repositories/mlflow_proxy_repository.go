// Package repositories defines MLflow UI proxy project, membership and addon lookup contracts.
package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

var ErrNotFound = errors.New("not found")

type Repository interface {
	ListProjects(ctx context.Context) ([]store.Project, error)
	IsMember(ctx context.Context, projectID, userID int64) (bool, error)
	GetAddon(ctx context.Context, projectID int64, name string) (store.Addon, error)
}
