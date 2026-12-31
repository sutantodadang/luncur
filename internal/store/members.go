package store

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/members/repositories"
	"github.com/sutantodadang/luncur/internal/members/services"
)

func (s *Store) memberService() *services.Service {
	return services.NewService(repositories.NewSQLiteRepository(s.db))
}

// mapMemberError preserves store's public error contract: caller-input
// rejections stay *ValidationError and missing rows stay ErrNotFound.
func mapMemberError(err error) error {
	if err == nil {
		return nil
	}
	var ve *services.ValidationError
	if errors.As(err, &ve) {
		return validationErrorf("%s", ve.Message)
	}
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// GetUserByEmail looks up a user by email (case-insensitive, matching
// CreateUser's normalization). Returns ErrNotFound when absent.
func (s *Store) GetUserByEmail(email string) (User, error) {
	u, err := s.memberService().GetUserByEmail(context.Background(), email)
	if err != nil {
		return User{}, mapMemberError(err)
	}
	return User{ID: u.ID, Email: u.Email, Role: u.Role}, nil
}

// AddMember adds userID to projectID's membership with the given role
// ("member" or "viewer"). Idempotent: re-adding an existing member updates
// their role.
func (s *Store) AddMember(projectID, userID int64, role string) error {
	return mapMemberError(s.memberService().AddMember(context.Background(), projectID, userID, role))
}

// MemberRole returns userID's role in projectID ("member"/"viewer"), or
// ErrNotFound when they are not a member.
func (s *Store) MemberRole(projectID, userID int64) (string, error) {
	role, err := s.memberService().MemberRole(context.Background(), projectID, userID)
	return role, mapMemberError(err)
}

// RemoveMember drops userID from projectID's membership. ErrNotFound when
// the membership didn't exist.
func (s *Store) RemoveMember(projectID, userID int64) error {
	return mapMemberError(s.memberService().RemoveMember(context.Background(), projectID, userID))
}

func (s *Store) IsMember(projectID, userID int64) (bool, error) {
	ok, err := s.memberService().IsMember(context.Background(), projectID, userID)
	return ok, mapMemberError(err)
}

// ListMembers returns projectID's members (email + role), ordered by email.
func (s *Store) ListMembers(projectID int64) ([]User, error) {
	list, err := s.memberService().ListMembers(context.Background(), projectID)
	if err != nil {
		return nil, mapMemberError(err)
	}
	var out []User
	for _, u := range list {
		out = append(out, User{ID: u.ID, Email: u.Email, Role: u.Role})
	}
	return out, nil
}

// ListProjectsFor returns the projects userID is a member of.
func (s *Store) ListProjectsFor(userID int64) ([]Project, error) {
	list, err := s.memberService().ListProjectsFor(context.Background(), userID)
	if err != nil {
		return nil, mapMemberError(err)
	}
	var out []Project
	for _, p := range list {
		out = append(out, Project{ID: p.ID, Name: p.Name, Namespace: p.Namespace})
	}
	return out, nil
}
