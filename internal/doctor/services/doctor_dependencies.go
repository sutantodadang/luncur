package services

import "context"

// Kubernetes is the cluster probe dependency used by doctor.
type Kubernetes interface {
	NodesReady(ctx context.Context) (total int, notReady []string, err error)
	ReadyPods(ctx context.Context, namespace, selector string) (ready, total int, err error)
}

// Registry is the registry catalog dependency used by doctor.
type Registry interface {
	Repositories(ctx context.Context) ([]string, error)
}
