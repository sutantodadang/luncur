// Package repositories defines runtime pod log discovery/stream contracts.
package repositories

import (
	"context"
	"io"
)

type Repository interface {
	PodsBySelector(ctx context.Context, namespace, selector string) ([]string, error)
	PodLogStream(ctx context.Context, namespace, pod string, follow bool, tailLines, sinceSeconds int64) (io.ReadCloser, error)
}
