// Package repositories defines project external S3 configuration persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// ProjectS3 is a project's external S3 configuration; keys are sealed with
// the same sealer as env vars.
type ProjectS3 struct {
	ProjectID    int64
	Endpoint     string
	Region       string
	Bucket       string
	AccessKeyEnc []byte
	SecretKeyEnc []byte
}

// Repository persists per-project external S3 configuration.
type Repository interface {
	Save(ctx context.Context, c ProjectS3) error
	Get(ctx context.Context, projectID int64) (ProjectS3, error)
	Delete(ctx context.Context, projectID int64) error
}
