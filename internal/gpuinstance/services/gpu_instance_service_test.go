package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/gpuinstance/repositories"
)

type fakeRepo struct {
	createdProvider    string
	createdExternalRef string
	createdLabel       string
	createdGPUName     string
	createdNumGPUs     int
	createdStatus      string
	createCalls        int
	createErr          error

	gotID    int64
	getCalls int
	getErr   error

	listCalls int
	list      []repositories.GPUInstance
	listErr   error

	markID    int64
	markCalls int
	markErr   error
}

func (f *fakeRepo) Create(_ context.Context, provider, externalRef, label, gpuName string, numGPUs int, status string) (repositories.GPUInstance, error) {
	f.createCalls++
	f.createdProvider, f.createdExternalRef, f.createdLabel = provider, externalRef, label
	f.createdGPUName, f.createdNumGPUs, f.createdStatus = gpuName, numGPUs, status
	if f.createErr != nil {
		return repositories.GPUInstance{}, f.createErr
	}
	return repositories.GPUInstance{
		ID: 1, Provider: provider, ExternalRef: externalRef, Label: label,
		GPUName: gpuName, NumGPUs: numGPUs, Status: status,
	}, nil
}

func (f *fakeRepo) Get(_ context.Context, id int64) (repositories.GPUInstance, error) {
	f.getCalls++
	f.gotID = id
	return repositories.GPUInstance{ID: id}, f.getErr
}

func (f *fakeRepo) List(_ context.Context) ([]repositories.GPUInstance, error) {
	f.listCalls++
	return f.list, f.listErr
}

func (f *fakeRepo) MarkDestroyed(_ context.Context, id int64) error {
	f.markCalls++
	f.markID = id
	return f.markErr
}

func TestCreateDefaultsToActive(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo)

	g, err := svc.Create(context.Background(), "vastai", "ref-1", "gpu-1", "RTX 4090", 2)
	if err != nil {
		t.Fatal(err)
	}
	if repo.createCalls != 1 || repo.createdStatus != "active" ||
		repo.createdProvider != "vastai" || repo.createdExternalRef != "ref-1" ||
		repo.createdLabel != "gpu-1" || repo.createdGPUName != "RTX 4090" || repo.createdNumGPUs != 2 {
		t.Fatalf("create delegation = %+v", repo)
	}
	if g.Status != "active" {
		t.Fatalf("status = %q, want active", g.Status)
	}
}

func TestCreateWithStatusAndGetListMarkDelegate(t *testing.T) {
	repo := &fakeRepo{
		list:    []repositories.GPUInstance{{ID: 7}},
		getErr:  repositories.ErrNotFound,
		markErr: repositories.ErrNotFound,
	}
	svc := NewService(repo)
	ctx := context.Background()

	if _, err := svc.CreateWithStatus(ctx, "nebius", "", "gpu-1", "H100", 1, "renting"); err != nil {
		t.Fatal(err)
	}
	if repo.createdStatus != "renting" {
		t.Fatalf("status = %q, want renting", repo.createdStatus)
	}

	if _, err := svc.Get(ctx, 42); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get err = %v, want ErrNotFound", err)
	}
	if repo.gotID != 42 {
		t.Fatalf("got id = %d, want 42", repo.gotID)
	}

	list, err := svc.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != 7 {
		t.Fatalf("list = %+v, %v", list, err)
	}

	if err := svc.MarkDestroyed(ctx, 9); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("mark err = %v, want ErrNotFound", err)
	}
	if repo.markID != 9 {
		t.Fatalf("mark id = %d, want 9", repo.markID)
	}
}

func TestCreatePropagatesError(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{createErr: boom}
	svc := NewService(repo)

	if _, err := svc.Create(context.Background(), "vastai", "1", "gpu", "H100", 1); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}
