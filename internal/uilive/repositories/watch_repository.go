// Package repositories defines bounded UI watch invalidation contracts.
package repositories

import "context"

// WatchEvent is a coalescable invalidation. It never carries resource data or
// secret values.
type WatchEvent struct {
	Namespace string
	Kind      string
	Sequence  uint64
}

type WatchRepository interface {
	Subscribe(ctx context.Context, namespace string) (<-chan WatchEvent, error)
	Publish(namespace, kind string)
}
