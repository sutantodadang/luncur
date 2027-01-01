package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/addonrestore/repositories"
)

type fakeRestoreRepo struct {
	addon repositories.Addon
	err   error
}

func (f *fakeRestoreRepo) GetAddon(context.Context, int64, string) (repositories.Addon, error) {
	return f.addon, f.err
}

func TestRestorePrepareAndRun(t *testing.T) {
	repo := &fakeRestoreRepo{addon: repositories.Addon{ID: 1, Name: "db", Type: "postgres"}}
	restored := ""
	svc := NewService(Dependencies{
		Repository:    repo,
		ExecAvailable: func() bool { return true },
		Restore: func(_ context.Context, a repositories.Addon, dump []byte) error {
			restored = a.Name + ":" + string(dump)
			return nil
		},
	})
	a, err := svc.Prepare(context.Background(), 1, "db")
	if err != nil || a.Name != "db" {
		t.Fatalf("prepare a=%+v err=%v", a, err)
	}
	if err := svc.Restore(context.Background(), a, []byte("SQL")); err != nil || restored != "db:SQL" {
		t.Fatalf("restore err=%v restored=%q", err, restored)
	}
	repo.err = repositories.ErrNotFound
	if _, err := svc.Prepare(context.Background(), 1, "db"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not found err=%v", err)
	}
	repo.err = nil
	repo.addon.Type = "minio"
	if _, err := svc.Prepare(context.Background(), 1, "db"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported err=%v", err)
	}
	svc.deps.ExecAvailable = func() bool { return false }
	if _, err := svc.Prepare(context.Background(), 1, "db"); !errors.Is(err, ErrExecUnavailable) {
		t.Fatalf("exec err=%v", err)
	}
}
