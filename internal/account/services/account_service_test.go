package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/account/repositories"
)

type fakeAccountRepo struct {
	authErr   error
	updateErr error
	updated   string
}

func (f *fakeAccountRepo) Authenticate(context.Context, string, string) error { return f.authErr }
func (f *fakeAccountRepo) UpdatePassword(_ context.Context, _ int64, p string) error {
	f.updated = p
	return f.updateErr
}
func (f *fakeAccountRepo) UpdateEmail(_ context.Context, _ int64, e string) error {
	f.updated = e
	return f.updateErr
}

func TestAccountServicePasswordEmailAndErrors(t *testing.T) {
	repo := &fakeAccountRepo{}
	svc := NewAccountManagementService(repo)
	if err := svc.ChangePassword(context.Background(), 1, "a@b.co", "old", "newpassword"); err != nil || repo.updated != "newpassword" {
		t.Fatalf("change password = %v updated=%q", err, repo.updated)
	}
	email, err := svc.ChangeEmail(context.Background(), 1, "a@b.co", "old", " New@B.co ")
	if err != nil || email != "new@b.co" {
		t.Fatalf("change email = %q, %v", email, err)
	}
	repo.authErr = repositories.ErrAuthFailed
	if err := svc.ChangePassword(context.Background(), 1, "a@b.co", "bad", "x"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("bad password error = %v", err)
	}
	if _, err := svc.ChangeEmail(context.Background(), 1, "a@b.co", "bad", "x"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("bad email password error = %v", err)
	}
	repo.authErr = nil
	repo.updateErr = repositories.ErrEmailTaken
	if _, err := svc.ChangeEmail(context.Background(), 1, "a@b.co", "old", "taken@b.co"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("taken error = %v", err)
	}
	repo.updateErr = repositories.ErrNotFound
	if err := svc.AdminSetPassword(context.Background(), 99, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing error = %v", err)
	}
	repo.updateErr = &repositories.ValidationError{Message: "password too short"}
	if err := svc.AdminSetPassword(context.Background(), 1, "x"); err == nil {
		t.Fatal("expected validation error")
	}
}
