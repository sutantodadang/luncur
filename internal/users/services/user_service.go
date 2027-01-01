// Package services contains user management policy.
package services

import (
	"context"

	"github.com/sutantodadang/luncur/internal/users/repositories"
)

var (
	ErrEmailTaken = repositories.ErrEmailTaken
	ErrNotFound   = repositories.ErrNotFound
)

type ValidationError = repositories.ValidationError

type Service interface {
	Create(ctx context.Context, email, password, role string) (repositories.User, error)
	List(ctx context.Context) ([]repositories.User, error)
	Delete(ctx context.Context, id int64) error
}

type UserService struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *UserService {
	return &UserService{repo: repo}
}

func (s *UserService) Create(ctx context.Context, email, password, role string) (repositories.User, error) {
	return s.repo.Create(ctx, email, password, role)
}

func (s *UserService) List(ctx context.Context) ([]repositories.User, error) {
	return s.repo.List(ctx)
}

func (s *UserService) Delete(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}
