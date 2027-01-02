package services

import "context"

// Notice is an authorized invalidation/reset signal. It contains no resource
// identifiers, payloads, log bodies or secrets.
type Notice struct {
	Kind     string `json:"kind"`
	Sequence uint64 `json:"sequence"`
}

type SubscriptionService interface {
	Subscribe(ctx context.Context, namespace string) (<-chan Notice, error)
}
