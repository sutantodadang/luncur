// Package repositories defines server image update contracts.
package repositories

import "context"

type ImageUpdater interface {
	SetDeploymentImage(ctx context.Context, namespace, name, container, image string) error
}
