package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/users/repositories"
)

type fakeUserRepo struct {
	user repositories.User
	list []repositories.User
	err  error
}

func (f *fakeUserRepo) Create(context.Context, string, string, string) (repositories.User, error) {
	return f.user, f.err
}
func (f *fakeUserRepo) List(context.Context) ([]repositories.User, error) { return f.list, f.err }
func (f *fakeUserRepo) Delete(context.Context, int64) error               { return f.err }

func TestUserServiceDelegates(t *testing.T) {
	repo := &fakeUserRepo{user: repositories.User{ID: 1, Email: "a@b.co", Role: "member"}, list: []repositories.User{{ID: 1}}}
	svc := NewService(repo)
	u, err := svc.Create(context.Background(), "a@b.co", "pw123456", "member")
	if err != nil || u.Email != "a@b.co" {
		t.Fatalf("u=%+v err=%v", u, err)
	}
	if list, err := svc.List(context.Background()); err != nil || len(list) != 1 {
		t.Fatalf("list=%v err=%v", list, err)
	}
	repo.err = ErrEmailTaken
	if _, err := svc.Create(context.Background(), "a@b.co", "pw123456", "member"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err=%v", err)
	}
	repo.err = &ValidationError{Message: "bad role"}
	var ve *ValidationError
	if _, err := svc.Create(context.Background(), "a@b.co", "pw123456", "bad"); !errors.As(err, &ve) || ve.Error() != "bad role" {
		t.Fatalf("validation err=%v", err)
	}
	repo.err = ErrNotFound
	if err := svc.Delete(context.Background(), 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete err=%v", err)
	}
}
