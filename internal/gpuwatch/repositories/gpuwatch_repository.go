// Package repositories defines GPU node watch and idle-instance cleanup contracts.
package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

var (
	ErrKubeUnavailable     = errors.New("kubernetes is not configured")
	ErrProviderUnavailable = errors.New("gpu provider resolver is not configured")
)

type Node struct {
	GPU bool
}

type Repository interface {
	ListNodes(ctx context.Context) ([]Node, error)
	RenderGPUObjects(namespace string) ([]render.Object, error)
	ApplyGPUObjects(ctx context.Context, namespace string, objs []render.Object) error
	GPUBusyNodes(ctx context.Context, pendingGrace time.Duration) (busy map[string]bool, stuck []string, err error)
	ListGPUInstances(ctx context.Context) ([]store.GPUInstance, error)
	GetSetting(ctx context.Context, key string) (string, error)
	DestroyGPUInstance(ctx context.Context, g store.GPUInstance) error
	MarkGPUInstanceDestroyed(ctx context.Context, id int64) error
}
