package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/members/repositories"
)

type fakeMemberRepo struct {
	email     string
	addRole   string
	addCalls  int
	addErr    error
	removed   bool
	role      string
	members   []repositories.User
	projects  []repositories.Project
	getErr    error
	roleErr   error
	removeErr error
}

func (f *fakeMemberRepo) GetUserByEmail(_ context.Context, email string) (repositories.User, error) {
	f.email = email
	return repositories.User{ID: 7, Email: email, Role: "member"}, f.getErr
}

func (f *fakeMemberRepo) Add(_ context.Context, _, _ int64, role string) error {
	f.addCalls++
	f.addRole = role
	return f.addErr
}

func (f *fakeMemberRepo) Role(context.Context, int64, int64) (string, error) {
	return f.role, f.roleErr
}

func (f *fakeMemberRepo) Remove(context.Context, int64, int64) error {
	f.removed = true
	return f.removeErr
}

func (f *fakeMemberRepo) IsMember(context.Context, int64, int64) (bool, error) {
	return f.role != "", f.roleErr
}

func (f *fakeMemberRepo) ListMembers(context.Context, int64) ([]repositories.User, error) {
	return f.members, nil
}

func (f *fakeMemberRepo) ListProjectsFor(context.Context, int64) ([]repositories.Project, error) {
	return f.projects, nil
}

func TestAddMemberRejectsInvalidRoleBeforeRepo(t *testing.T) {
	repo := &fakeMemberRepo{}
	svc := NewService(repo)
	err := svc.AddMember(context.Background(), 1, 2, "owner")
	var ve *ValidationError
	if !errors.As(err, &ve) || err.Error() != `invalid role "owner" (must be member or viewer)` {
		t.Fatalf("err = %v, want ValidationError", err)
	}
	if repo.addCalls != 0 {
		t.Fatalf("repo called %d times for invalid role", repo.addCalls)
	}
	for _, role := range []string{"member", "viewer"} {
		if err := svc.AddMember(context.Background(), 1, 2, role); err != nil {
			t.Fatalf("AddMember(%q) = %v", role, err)
		}
		if repo.addRole != role {
			t.Fatalf("delegated role = %q, want %q", repo.addRole, role)
		}
	}
}

func TestGetUserByEmailNormalizesInput(t *testing.T) {
	repo := &fakeMemberRepo{}
	svc := NewService(repo)
	u, err := svc.GetUserByEmail(context.Background(), "  M@B.CO ")
	if err != nil || u.ID != 7 {
		t.Fatalf("GetUserByEmail = %+v err=%v", u, err)
	}
	if repo.email != "m@b.co" {
		t.Fatalf("repo email = %q, want normalized m@b.co", repo.email)
	}
}

func TestDelegationAndErrorPassthrough(t *testing.T) {
	sentinel := errors.New("boom")
	repo := &fakeMemberRepo{
		role:      "viewer",
		members:   []repositories.User{{ID: 1, Email: "a@b.co"}},
		projects:  []repositories.Project{{ID: 2, Name: "p"}},
		roleErr:   sentinel,
		removeErr: sentinel,
	}
	svc := NewService(repo)

	if role, err := svc.MemberRole(context.Background(), 1, 2); role != "viewer" || !errors.Is(err, sentinel) {
		t.Fatalf("MemberRole = %q, %v; want viewer, sentinel", role, err)
	}
	if err := svc.RemoveMember(context.Background(), 1, 2); !repo.removed || !errors.Is(err, sentinel) {
		t.Fatalf("RemoveMember = %v, removed=%v; want sentinel", err, repo.removed)
	}
	if _, err := svc.IsMember(context.Background(), 1, 2); !errors.Is(err, sentinel) {
		t.Fatalf("IsMember err = %v, want sentinel", err)
	}
	if list, err := svc.ListMembers(context.Background(), 1); err != nil || len(list) != 1 || list[0].Email != "a@b.co" {
		t.Fatalf("ListMembers = %+v, %v", list, err)
	}
	if list, err := svc.ListProjectsFor(context.Background(), 1); err != nil || len(list) != 1 || list[0].ID != 2 {
		t.Fatalf("ListProjectsFor = %+v, %v", list, err)
	}
}
