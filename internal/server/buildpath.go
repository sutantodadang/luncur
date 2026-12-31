package server

import "github.com/sutantodadang/luncur/internal/buildpath/services"

// validBuildPath delegates to the buildpath service for existing server callers.
func validBuildPath(p string) (string, error) {
	return services.Validate(p)
}
