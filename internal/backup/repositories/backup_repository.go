// Package repositories defines backup persistence contracts and providers.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("backup not found")

type Backup struct {
	ID        int64
	Path      string
	SizeBytes int64
	Uploaded  bool
	CreatedAt string
}

type Addon struct {
	ID            int64
	ProjectID     int64
	EnvironmentID int64
	Name          string
	Type          string
}

type Project struct {
	ID        int64
	Name      string
	Namespace string
}

type Environment struct {
	Namespace string
}

type BackupRepository interface {
	Create(ctx context.Context, path string, sizeBytes int64, uploaded bool) (Backup, error)
	List(ctx context.Context) ([]Backup, error)
	Delete(ctx context.Context, id int64) error
	SnapshotDatabase(ctx context.Context, destPath string) error
}

type DataRepository interface {
	AllAddons(ctx context.Context) ([]Addon, error)
	ProjectByID(ctx context.Context, id int64) (Project, error)
	EnvironmentByID(ctx context.Context, id int64) (Environment, error)
	Setting(ctx context.Context, key string) (string, error)
}

type Pinger interface {
	Ping(ctx context.Context) error
}
