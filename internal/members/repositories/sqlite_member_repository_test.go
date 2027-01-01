package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/members/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openMembersTest(t *testing.T) (*store.Store, *repositories.SQLiteRepository) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "members.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, repositories.NewSQLiteRepository(st.DB())
}

func TestSQLiteRepositoryMembershipLifecycle(t *testing.T) {
	st, repo := openMembersTest(t)
	ctx := context.Background()

	p, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser("m@b.co", "pw123456", "member")
	if err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetUserByEmail(ctx, "m@b.co")
	if err != nil || got.ID != u.ID || got.Email != "m@b.co" || got.Role != "member" {
		t.Fatalf("GetUserByEmail = %+v err=%v", got, err)
	}
	if _, err := repo.GetUserByEmail(ctx, "missing@b.co"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing user err = %v, want ErrNotFound", err)
	}

	if ok, err := repo.IsMember(ctx, p.ID, u.ID); err != nil || ok {
		t.Fatalf("IsMember before add = %v, %v", ok, err)
	}
	if _, err := repo.Role(ctx, p.ID, u.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("Role before add = %v, want ErrNotFound", err)
	}

	if err := repo.Add(ctx, p.ID, u.ID, "viewer"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Add(ctx, p.ID, u.ID, "member"); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.IsMember(ctx, p.ID, u.ID); err != nil || !ok {
		t.Fatalf("IsMember after add = %v, %v", ok, err)
	}
	if role, err := repo.Role(ctx, p.ID, u.ID); err != nil || role != "member" {
		t.Fatalf("Role after re-add = %q, %v", role, err)
	}

	members, err := repo.ListMembers(ctx, p.ID)
	if err != nil || len(members) != 1 || members[0].ID != u.ID || members[0].Email != "m@b.co" || members[0].Role != "member" {
		t.Fatalf("ListMembers = %+v err=%v", members, err)
	}
	projects, err := repo.ListProjectsFor(ctx, u.ID)
	if err != nil || len(projects) != 1 || projects[0].ID != p.ID || projects[0].Name != "shop" || projects[0].Namespace != p.Namespace {
		t.Fatalf("ListProjectsFor = %+v err=%v", projects, err)
	}

	if err := repo.Remove(ctx, p.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Remove(ctx, p.ID, u.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second remove = %v, want ErrNotFound", err)
	}
	if ok, err := repo.IsMember(ctx, p.ID, u.ID); err != nil || ok {
		t.Fatalf("IsMember after remove = %v, %v", ok, err)
	}
}
