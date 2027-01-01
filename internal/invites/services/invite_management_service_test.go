package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/invites/repositories"
)

type fakeInviteRepo struct {
	createdToken string
	createdExp   time.Time
	createErr    error
	inv          repositories.Invite
	validErr     error
	markErr      error
	revokeErr    error
}

func (f *fakeInviteRepo) Create(_ context.Context, token, role string, by int64, exp time.Time) (repositories.Invite, error) {
	f.createdToken, f.createdExp = token, exp
	if f.createErr != nil {
		return repositories.Invite{}, f.createErr
	}
	return repositories.Invite{Token: token, Role: role, CreatedBy: by}, nil
}
func (f *fakeInviteRepo) List(context.Context) ([]repositories.Invite, error) {
	return []repositories.Invite{f.inv}, nil
}
func (f *fakeInviteRepo) GetValid(context.Context, string) (repositories.Invite, error) {
	return f.inv, f.validErr
}
func (f *fakeInviteRepo) MarkUsed(context.Context, string, int64) error { return f.markErr }
func (f *fakeInviteRepo) Revoke(context.Context, string) error          { return f.revokeErr }

func TestInviteServiceCreateValidatesRoleAndExpiry(t *testing.T) {
	repo := &fakeInviteRepo{}
	svc := NewInviteManagementService(repo)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	inv, err := svc.Create(context.Background(), "member", 1)
	if err != nil || len(inv.Token) != 32 || !repo.createdExp.Equal(now.Add(7*24*time.Hour)) || repo.createdExp.Sub(now) != inviteLifetime {
		t.Fatalf("invite = %+v exp=%s err=%v", inv, repo.createdExp, err)
	}
	if _, err := svc.Create(context.Background(), "owner", 1); err == nil {
		t.Fatal("invalid role accepted")
	}
}

func TestInviteServiceErrorsAndLifecycle(t *testing.T) {
	repo := &fakeInviteRepo{validErr: repositories.ErrNotFound, markErr: repositories.ErrNotFound, revokeErr: repositories.ErrNotFound}
	svc := NewInviteManagementService(repo)
	if _, err := svc.GetValid(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get error = %v", err)
	}
	if err := svc.MarkUsed(context.Background(), "x", 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mark error = %v", err)
	}
	if err := svc.Revoke(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke error = %v", err)
	}
	repo.validErr, repo.markErr, repo.revokeErr = nil, nil, nil
	repo.inv = repositories.Invite{Token: "t", Role: "member"}
	if got, err := svc.GetValid(context.Background(), "t"); err != nil || got.Token != "t" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if err := svc.MarkUsed(context.Background(), "t", 2); err != nil {
		t.Fatal(err)
	}
	if err := svc.Revoke(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
}
