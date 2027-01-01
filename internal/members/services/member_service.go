// Package services contains project-membership validation and orchestration.
package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutantodadang/luncur/internal/members/repositories"
)

// ValidationError signals bad caller input so HTTP handlers can map it to a 400.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func validationErrorf(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

// GetUserByEmail normalizes the email like CreateUser before looking it up.
func (s *Service) GetUserByEmail(ctx context.Context, email string) (repositories.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	return s.repo.GetUserByEmail(ctx, email)
}

// AddMember adds userID to projectID's membership with role "member" or
// "viewer". Idempotent: re-adding updates the role.
func (s *Service) AddMember(ctx context.Context, projectID, userID int64, role string) error {
	if role != "member" && role != "viewer" {
		return validationErrorf("invalid role %q (must be member or viewer)", role)
	}
	return s.repo.Add(ctx, projectID, userID, role)
}

func (s *Service) MemberRole(ctx context.Context, projectID, userID int64) (string, error) {
	return s.repo.Role(ctx, projectID, userID)
}

func (s *Service) RemoveMember(ctx context.Context, projectID, userID int64) error {
	return s.repo.Remove(ctx, projectID, userID)
}

func (s *Service) IsMember(ctx context.Context, projectID, userID int64) (bool, error) {
	return s.repo.IsMember(ctx, projectID, userID)
}

func (s *Service) ListMembers(ctx context.Context, projectID int64) ([]repositories.User, error) {
	return s.repo.ListMembers(ctx, projectID)
}

func (s *Service) ListProjectsFor(ctx context.Context, userID int64) ([]repositories.Project, error) {
	return s.repo.ListProjectsFor(ctx, userID)
}
