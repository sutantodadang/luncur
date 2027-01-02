// Package repositories defines history and artifact storage contracts.
package repositories

import (
	"context"
	"io"
)

// ArtifactRepository streams one verified artifact. Provider URLs come only
// from trusted configuration; callers never supply arbitrary URLs.
type ArtifactRepository interface {
	Fetch(ctx context.Context, release, artifact string, dst io.Writer) error
}
