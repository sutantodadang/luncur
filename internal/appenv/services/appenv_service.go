// Package services contains app environment variable validation and orchestration.
package services

import (
	"context"
	"fmt"
	"regexp"

	"github.com/sutantodadang/luncur/internal/appenv/repositories"
)

// ValidationError signals bad caller input so HTTP handlers can map it to a 400.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func validationErrorf(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

var envKeyRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// ValidateKey checks an env key against the accepted uppercase identifier shape.
func ValidateKey(key string) error {
	if !envKeyRe.MatchString(key) {
		return validationErrorf("invalid env key %q (must match [A-Z_][A-Z0-9_]*)", key)
	}
	return nil
}

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// SetEnv upserts one env var. Values arrive already sealed - the store
// never sees plaintext.
func (s *Service) SetEnv(ctx context.Context, appID int64, key string, sealed []byte) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	return s.repo.SetEnv(ctx, appID, key, sealed)
}

func (s *Service) UnsetEnv(ctx context.Context, appID int64, key string) error {
	return s.repo.UnsetEnv(ctx, appID, key)
}

// ReplaceEnv swaps an app's entire env-var set for vars in one transaction:
// every existing row is deleted, then each entry inserted. Values are
// sealed bytes - same contract as SetEnv. Keys are validated up front so an
// invalid key rejects the whole call without touching the existing set.
func (s *Service) ReplaceEnv(ctx context.Context, appID int64, vars map[string][]byte) error {
	for k := range vars {
		if err := ValidateKey(k); err != nil {
			return err
		}
	}
	return s.repo.ReplaceEnv(ctx, appID, vars)
}

func (s *Service) ListEnv(ctx context.Context, appID int64) (map[string][]byte, error) {
	return s.repo.ListEnv(ctx, appID)
}
