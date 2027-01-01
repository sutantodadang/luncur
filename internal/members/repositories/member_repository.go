// Package repositories defines project-membership persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// User is the membership-facing view of a user row.
type User struct {
	ID    int64
	Email string
	Role  string
}

// Project is the membership-facing view of a project row.
type Project struct {
	ID        int64
	Name      string
	Namespace string
}

// Repository persists project memberships and the lookups they support.
type Repository interface {
	GetUserByEmail(ctx context.Context, email string) (User, error)
	Add(ctx context.Context, projectID, userID int64, role string) error
	Role(ctx context.Context, projectID, userID int64) (string, error)
	Remove(ctx context.Context, projectID, userID int64) error
	IsMember(ctx context.Context, projectID, userID int64) (bool, error)
	ListMembers(ctx context.Context, projectID int64) ([]User, error)
	ListProjectsFor(ctx context.Context, userID int64) ([]Project, error)
}
