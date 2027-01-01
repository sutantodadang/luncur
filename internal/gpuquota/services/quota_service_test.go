package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/gpuquota/repositories"
	"github.com/sutantodadang/luncur/internal/render"
)

type fakeQuotaRepo struct {
	gpuQuota int64
	cpu, mem int64
	envNS    []string
	gpuSum   int64
	applied  int
	deleted  int
	ensured  int
	applyErr error
	quotaSet bool
}

func (f *fakeQuotaRepo) SetProjectGPUQuota(_ context.Context, _ int64, quota int64) error {
	f.gpuQuota = quota
	f.quotaSet = true
	return nil
}
func (f *fakeQuotaRepo) SetProjectResourceQuota(_ context.Context, _ int64, cpu, mem int64) error {
	f.cpu, f.mem = cpu, mem
	return nil
}
func (f *fakeQuotaRepo) ListEnvironmentNamespaces(context.Context, int64) ([]string, error) {
	return f.envNS, nil
}
func (f *fakeQuotaRepo) SumProjectGPURequests(context.Context, int64) (int64, error) {
	return f.gpuSum, nil
}
func (f *fakeQuotaRepo) EnsureNamespace(context.Context, string) error {
	f.ensured++
	return nil
}
func (f *fakeQuotaRepo) DeleteObject(context.Context, string, string, string) error {
	f.deleted++
	return nil
}
func (f *fakeQuotaRepo) Apply(context.Context, string, []render.Object) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applied++
	return nil
}

func TestQuotaServiceSyncAndValidation(t *testing.T) {
	repo := &fakeQuotaRepo{envNS: []string{"ns-a", "ns-b"}, gpuSum: 2}
	available := true
	svc := NewService(Dependencies{Repository: repo, KubeAvailable: func() bool { return available }})
	p := repositories.Project{ID: 1, Name: "p", Namespace: "ns-a", GPUQuota: 3}
	if err := svc.SetGPUQuota(context.Background(), p, 2); err != nil {
		t.Fatal(err)
	}
	if repo.gpuQuota != 2 || repo.applied != 2 || repo.ensured != 1 || repo.deleted != 0 {
		t.Fatalf("repo = %+v", repo)
	}
	if err := svc.SetGPUQuota(context.Background(), p, 0); err != nil || repo.deleted != 2 {
		t.Fatalf("delete quota err=%v deleted=%d", err, repo.deleted)
	}
	if err := svc.SetProjectQuota(context.Background(), p, 500, 256); err != nil || repo.cpu != 500 || repo.mem != 256 {
		t.Fatalf("project quota err=%v cpu=%d mem=%d", err, repo.cpu, repo.mem)
	}
	if err := svc.SetProjectQuota(context.Background(), p, 0, 0); err != nil || repo.deleted != 6 {
		t.Fatalf("delete project quota err=%v deleted=%d", err, repo.deleted)
	}
	if err := svc.ValidateGPUBudget(context.Background(), p, 2); err == nil {
		t.Fatal("over budget accepted")
	}
	if err := svc.ValidateGPUBudget(context.Background(), p, 1); err != nil {
		t.Fatalf("within budget err=%v", err)
	}
	if EffReplicas("cron", 5) != 1 || EffReplicas("web", 3) != 3 {
		t.Fatal("eff replicas mismatch")
	}
	repo.applyErr = errors.New("apply boom")
	var ke *KubeError
	if err := svc.SetGPUQuota(context.Background(), p, 2); !errors.As(err, &ke) {
		t.Fatalf("kube err=%v", err)
	}
	available = false
	if err := svc.SetGPUQuota(context.Background(), p, 1); err != nil {
		t.Fatalf("no kube err=%v", err)
	}
}
