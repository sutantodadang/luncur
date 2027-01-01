// Package repositories defines gateway setting and cluster apply contracts.
package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/render"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type Repository interface {
	GetSetting(ctx context.Context, key string) (string, error)
	Apply(ctx context.Context, namespace string, objects []render.Object) error
	WaitHTTPRoute(ctx context.Context, namespace, name string, poll time.Duration) error
}
