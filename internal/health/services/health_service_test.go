package services

import (
	"context"
	"errors"
	"testing"
)

type fakeHealthRepo struct {
	gotPath string
	err     error
}

func (f *fakeHealthRepo) SetHealthPath(_ context.Context, _ int64, path string) error {
	f.gotPath = path
	return f.err
}

func TestHealthServiceSetValidatesAndSyncs(t *testing.T) {
	repo := &fakeHealthRepo{}
	svc := NewHealthManagementService(repo)
	synced := ""
	err := svc.SetHealth(context.Background(), App{ID: 1, Kind: "web"}, "/healthz", func(_ context.Context, app App) error {
		synced = app.HealthPath
		return nil
	})
	if err != nil || repo.gotPath != "/healthz" || synced != "/healthz" {
		t.Fatalf("err=%v path=%q synced=%q", err, repo.gotPath, synced)
	}
	if err := svc.SetHealth(context.Background(), App{ID: 1, Kind: "web", Ejected: true}, "/x", nil); !errors.Is(err, ErrAppEjected) {
		t.Fatalf("ejected err=%v", err)
	}
	if err := svc.SetHealth(context.Background(), App{ID: 1, Kind: "worker"}, "/x", nil); !errors.Is(err, ErrKindMismatch) {
		t.Fatalf("kind err=%v", err)
	}
	repo.err = errors.New("bad path")
	if err := svc.SetHealth(context.Background(), App{ID: 1, Kind: "web"}, "healthz", nil); err == nil {
		t.Fatal("expected store validation error")
	}
}
