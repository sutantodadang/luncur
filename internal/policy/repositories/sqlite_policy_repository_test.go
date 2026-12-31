package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/policy/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestPolicyParsingAndValidation(t *testing.T) {
	steps, err := repositories.ParseCanarySteps("10%, 50%")
	if err != nil || len(steps) != 2 || steps[0] != 10 || steps[1] != 50 {
		t.Fatalf("steps = %v, %v", steps, err)
	}
	if got := repositories.FormatCanarySteps([]int{5, 20, 70}); got != "5,20,70" {
		t.Fatalf("format = %q", got)
	}
	for _, s := range []string{"", "0", "100", "50,50", "1,2,3,4,5,6"} {
		if _, err := repositories.ParseCanarySteps(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	if err := repositories.DefaultAppPolicy(1).Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	bad := repositories.DefaultAppPolicy(1)
	bad.Probe = "never"
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid probe accepted")
	}
}

func TestSQLitePolicyRepositoryRoundTrip(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	proj, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedProjectEnvironments(proj.ID); err != nil {
		t.Fatal(err)
	}
	proj, _ = st.GetProjectByID(proj.ID)
	env, _ := st.GetEnvironment(proj.ID, proj.DefaultEnv)
	app, err := st.CreateAppInEnv(env.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateAppInEnv(env.ID, "web2", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	dep, err := st.CreateDeployment(app.ID, "deploying", "x:1", 0)
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewSQLitePolicyRepository(st.DB())
	ctx := context.Background()

	if _, err := repo.GetAppPolicy(ctx, app.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing policy = %v", err)
	}
	p := repositories.DefaultAppPolicy(app.ID)
	p.Strategy, p.CanarySteps, p.AutoRollback = "canary", []int{5, 20, 70}, false
	if err := repo.SaveAppPolicy(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := repo.CopyAppPolicy(ctx, app.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetAppPolicy(ctx, other.ID)
	if err != nil || got.Strategy != "canary" || got.AutoRollback || repositories.FormatCanarySteps(got.CanarySteps) != "5,20,70" {
		t.Fatalf("copied policy = %+v, %v", got, err)
	}

	if o, err := repo.GetDeployOutcome(ctx, "missing"); err != nil || o != (repositories.DeployOutcome{}) {
		t.Fatalf("missing outcome = %+v, %v", o, err)
	}
	if err := repo.SetDeployProgress(ctx, dep.ID, 1, 3); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetDeployFailReason(ctx, dep.ID, "crash"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := repo.SetDeployReady(ctx, dep.ID, at); err != nil {
		t.Fatal(err)
	}
	o, err := repo.GetDeployOutcome(ctx, dep.ID)
	if err != nil || o.Ready != 1 || o.Want != 3 || o.FailReason != "crash" || o.ReadyAt != at.Format(time.RFC3339) {
		t.Fatalf("outcome = %+v, %v", o, err)
	}
}
