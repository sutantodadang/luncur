package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/hardening/repositories"
	"github.com/sutantodadang/luncur/internal/render"
)

type fakeHardeningRepo struct {
	settings  map[string]string
	policy    repositories.AppPolicy
	applied   []render.Object
	applyErr  error
	versionOK bool
}

func (f *fakeHardeningRepo) GetSetting(_ context.Context, key string) (string, error) {
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", errors.New("not found")
}
func (f *fakeHardeningRepo) GetAppPolicy(context.Context, int64) (repositories.AppPolicy, error) {
	return f.policy, nil
}
func (f *fakeHardeningRepo) Apply(_ context.Context, _ string, objects []render.Object) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applied = append(f.applied, objects...)
	return nil
}
func (f *fakeHardeningRepo) ServerVersionAtLeast(int, int) bool { return f.versionOK }

func TestHardeningDefaultsAndPolicy(t *testing.T) {
	repo := &fakeHardeningRepo{
		policy:    repositories.AppPolicy{Probe: "auto", RolloutTimeout: 300, Security: "baseline"},
		versionOK: true,
	}
	ready := false
	svc := NewService(Dependencies{
		Repository:    repo,
		KubeAvailable: func() bool { return true },
		ParseCPU: func(s string) (int64, error) {
			if s == "50m" {
				return 50, nil
			}
			return 100, nil
		},
		ParseMemory:       func(string) (int64, error) { return 64, nil },
		PriorityReady:     func() bool { return ready },
		MarkPriorityReady: func() { ready = true },
	})
	cpu, mem := svc.WorkloadDefaults(context.Background())
	if cpu != 50 || mem != 64 {
		t.Fatalf("defaults cpu=%d mem=%d", cpu, mem)
	}
	in := &render.Input{}
	svc.HardenInput(context.Background(), in, App{ID: 1, Kind: "web"})
	if in.DefaultCPUMilli != 50 || in.DefaultMemoryMB != 64 || !in.TCPProbe || in.PreStopSleep != 5 || in.ProgressDeadline != 300 || in.Security != "baseline" || in.PriorityClass != "" {
		t.Fatalf("in = %+v", in)
	}
	repo.settings = map[string]string{"default_cpu_request": "0", "default_memory_request": "128Mi", "gpu_pending_grace_minutes": "5"}
	repo.policy = repositories.AppPolicy{Probe: "off", RolloutTimeout: 600, Security: "relaxed"}
	svc.EnsurePriorityClasses(context.Background())
	if !ready || len(repo.applied) == 0 {
		t.Fatalf("priority ready=%v applied=%d", ready, len(repo.applied))
	}
	in = &render.Input{}
	svc.HardenInput(context.Background(), in, App{ID: 1, Kind: "cron"})
	if in.TCPProbe || in.ProgressDeadline != 600 || in.Security != "relaxed" || in.PriorityClass != render.PriorityClassBatch {
		t.Fatalf("tuned in = %+v", in)
	}
	if svc.GPUPendingGrace(context.Background()) != 5*time.Minute || svc.SystemPriority() != render.PriorityClassSystem {
		t.Fatal("grace/priority mismatch")
	}
	repo.applyErr = errors.New("boom")
	ready = false
	svc.EnsurePriorityClasses(context.Background())
	if ready {
		t.Fatal("marked ready after failed apply")
	}
	if got := WithPriority(render.Object{Kind: "Job", JSON: []byte(`{"metadata":{"name":"j"}}`)}, "batch"); string(got.JSON[len(got.JSON)-1:]) != "}" {
		t.Fatalf("withPriority json=%s", got.JSON)
	}
	var parsed map[string]any
	_ = json.Unmarshal(WithPriority(render.Object{Kind: "Job", JSON: []byte(`{"metadata":{"name":"j"}}`)}, "batch").JSON, &parsed)
}
