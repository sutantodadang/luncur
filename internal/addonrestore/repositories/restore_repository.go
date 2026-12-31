// Package repositories defines addon restore lookup contracts.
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

type Addon struct {
	ID            int64
	ProjectID     int64
	EnvironmentID int64
	Name          string
	Type          string
}

type Repository interface {
	GetAddon(ctx context.Context, projectID int64, name string) (Addon, error)
}
