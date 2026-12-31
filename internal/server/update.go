package server

import (
	"context"

	selfupdateservices "github.com/sutantodadang/luncur/internal/selfupdate/services"
)

var errInvalidUpdateRequest = selfupdateservices.ErrInvalidRequest

// updateServerImage is the shared core of the API and UI self-update forms.
func (s *server) updateServerImage(ctx context.Context, version, image string) (string, error) {
	if s.update == nil {
		return "", selfupdateservices.ErrKubeUnavailable
	}
	return s.update.UpdateServerImage(ctx, version, image)
}
