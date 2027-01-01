package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/addon/repositories"
)

type fakeAddonRepo struct {
	created       bool
	createInput   [5]any
	createErr     error
	attachErr     error
	detachErr     error
	deleteErr     error
	setEnvErr     error
	setVersionErr error
	getErr        error
	listErr       error
	appIDs        []int64
	appIDsErr     error
}

func (f *fakeAddonRepo) Create(_ context.Context, _ int64, typ, name, version string, sizeGB int, credsEnc []byte) (repositories.Addon, error) {
	f.created = true
	f.createInput = [5]any{typ, name, version, sizeGB, credsEnc}
	if f.createErr != nil {
		return repositories.Addon{}, f.createErr
	}
	return repositories.Addon{ID: 1, Type: typ, Name: name, Version: version, SizeGB: sizeGB, CredsEnc: credsEnc}, nil
}

func (f *fakeAddonRepo) Get(context.Context, int64, string) (repositories.Addon, error) {
	return repositories.Addon{ID: 2, Name: "db1"}, f.getErr
}

func (f *fakeAddonRepo) List(context.Context, int64) ([]repositories.Addon, error) {
	return []repositories.Addon{{ID: 1}}, f.listErr
}

func (f *fakeAddonRepo) All(context.Context) ([]repositories.Addon, error) {
	return []repositories.Addon{{ID: 1}}, f.listErr
}

func (f *fakeAddonRepo) ListForApp(context.Context, int64) ([]repositories.Addon, error) {
	return []repositories.Addon{{ID: 1}}, f.listErr
}

func (f *fakeAddonRepo) ListForEnv(context.Context, int64) ([]repositories.Addon, error) {
	return []repositories.Addon{{ID: 1}}, f.listErr
}

func (f *fakeAddonRepo) SetEnvironmentID(context.Context, int64, int64) error {
	return f.setEnvErr
}

func (f *fakeAddonRepo) SetVersion(context.Context, int64, string) error {
	return f.setVersionErr
}

func (f *fakeAddonRepo) Delete(context.Context, int64) error {
	return f.deleteErr
}

func (f *fakeAddonRepo) Attach(context.Context, int64, int64) error {
	return f.attachErr
}

func (f *fakeAddonRepo) Detach(context.Context, int64, int64) error {
	return f.detachErr
}

func (f *fakeAddonRepo) AppIDsForAddon(context.Context, int64) ([]int64, error) {
	return f.appIDs, f.appIDsErr
}

func TestCreateAddonValidationAndDefaults(t *testing.T) {
	repo := &fakeAddonRepo{}
	svc := NewService(repo)
	ctx := context.Background()

	if _, err := svc.CreateAddon(ctx, 1, "mysql", "db1", "8", 1, nil); err == nil || err.Error() != `unsupported addon type "mysql" (postgres|redis|minio|mlflow)` {
		t.Fatalf("bad type err = %v", err)
	}
	if _, err := svc.CreateAddon(ctx, 1, "postgres", "Bad_Name", "16", 1, nil); err == nil || err.Error() != `invalid addon name "Bad_Name" (lowercase letters, digits, dashes; max 40 chars)` {
		t.Fatalf("bad name err = %v", err)
	}
	if repo.created {
		t.Fatal("repo called for invalid input")
	}

	a, err := svc.CreateAddon(ctx, 1, "postgres", "db1", "16", 0, []byte("sealed"))
	if err != nil || a.ID != 1 {
		t.Fatalf("create = %+v, %v", a, err)
	}
	if repo.createInput[3] != 1 {
		t.Fatalf("sizeGB = %v, want default 1", repo.createInput[3])
	}
	if _, err := svc.CreateAddon(ctx, 1, "redis", "cache1", "7", 5, nil); err != nil || repo.createInput[3] != 5 {
		t.Fatalf("explicit size not passed: %v, %v", repo.createInput[3], err)
	}
}

func TestCreateAddonMapsDuplicate(t *testing.T) {
	repo := &fakeAddonRepo{createErr: repositories.ErrDuplicate}
	svc := NewService(repo)
	_, err := svc.CreateAddon(context.Background(), 1, "postgres", "db1", "16", 1, nil)
	if err == nil || err.Error() != `addon "db1" already exists in this project` {
		t.Fatalf("duplicate err = %v", err)
	}
}

func TestAttachAddonMapsAlreadyAttached(t *testing.T) {
	svc := NewService(&fakeAddonRepo{attachErr: repositories.ErrAlreadyAttached})
	err := svc.AttachAddon(context.Background(), 1, 2)
	if err == nil || err.Error() != "addon is already attached to this app" {
		t.Fatalf("duplicate attach err = %v", err)
	}
}

func TestDelegationAndErrorPassthrough(t *testing.T) {
	sentinel := errors.New("boom")
	repo := &fakeAddonRepo{
		getErr:        sentinel,
		listErr:       sentinel,
		setEnvErr:     sentinel,
		setVersionErr: sentinel,
		deleteErr:     sentinel,
		detachErr:     sentinel,
		appIDsErr:     sentinel,
		appIDs:        []int64{3, 4},
	}
	svc := NewService(repo)
	ctx := context.Background()

	if a, err := svc.GetAddon(ctx, 1, "db1"); a.ID != 2 || !errors.Is(err, sentinel) {
		t.Fatalf("GetAddon = %+v, %v", a, err)
	}
	for name, call := range map[string]func() error{
		"ListAddons":            func() error { _, err := svc.ListAddons(ctx, 1); return err },
		"AllAddons":             func() error { _, err := svc.AllAddons(ctx); return err },
		"AddonsForApp":          func() error { _, err := svc.AddonsForApp(ctx, 1); return err },
		"AddonsForEnv":          func() error { _, err := svc.AddonsForEnv(ctx, 1); return err },
		"SetAddonEnvironmentID": func() error { return svc.SetAddonEnvironmentID(ctx, 1, 2) },
		"SetAddonVersion":       func() error { return svc.SetAddonVersion(ctx, 1, "17") },
		"DeleteAddon":           func() error { return svc.DeleteAddon(ctx, 1) },
		"DetachAddon":           func() error { return svc.DetachAddon(ctx, 1, 2) },
	} {
		if err := call(); !errors.Is(err, sentinel) {
			t.Fatalf("%s err = %v, want sentinel", name, err)
		}
	}
	if ids, err := svc.AppIDsForAddon(ctx, 1); len(ids) != 2 || !errors.Is(err, sentinel) {
		t.Fatalf("AppIDsForAddon = %v, %v", ids, err)
	}
}
