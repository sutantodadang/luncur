package repositories_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/appusage/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func seedUsageApp(t *testing.T, st *store.Store) int64 {
	t.Helper()
	proj, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedProjectEnvironments(proj.ID); err != nil {
		t.Fatal(err)
	}
	proj, err = st.GetProjectByID(proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	env, err := st.GetEnvironment(proj.ID, proj.DefaultEnv)
	if err != nil {
		t.Fatal(err)
	}
	app, err := st.CreateAppInEnv(env.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	return app.ID
}

func TestSQLiteRepositoryUpsertAndSummary(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	appID := seedUsageApp(t, st)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	u := repositories.UsageHour{Hour: "2026-01-10T10", CPUP95Milli: 100, CPUMaxMilli: 120, MemMaxMB: 200, Samples: 60}
	if err := repo.UpsertHour(ctx, appID, u); err != nil {
		t.Fatal(err)
	}
	// Same (app_id, hour) replaces instead of accumulating.
	u.CPUP95Milli, u.CPUMaxMilli, u.MemMaxMB, u.Samples = 150, 180, 220, 30
	if err := repo.UpsertHour(ctx, appID, u); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertHour(ctx, appID, repositories.UsageHour{
		Hour: "2026-01-10T11", CPUP95Milli: 80, CPUMaxMilli: 90, MemMaxMB: 210, Samples: 10,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertHour(ctx, appID, repositories.UsageHour{
		Hour: "2026-01-09T11", CPUP95Milli: 500, CPUMaxMilli: 500, MemMaxMB: 500, Samples: 10,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := repo.SummarySince(ctx, appID, "2026-01-10T00")
	if err != nil {
		t.Fatal(err)
	}
	want := repositories.UsageSummary{Hours: 2, CPUP95Milli: 150, CPUMaxMilli: 180, MemMaxMB: 220}
	if got != want {
		t.Fatalf("summary = %+v, want %+v", got, want)
	}

	got, err = repo.SummarySince(ctx, appID, "2026-01-11T00")
	if err != nil || got != (repositories.UsageSummary{}) {
		t.Fatalf("empty summary = %+v, %v", got, err)
	}
}

func TestSQLiteRepositoryDeleteBefore(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	appID := seedUsageApp(t, st)
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	for _, hour := range []string{"2025-12-31T23", "2026-01-01T00", "2026-01-01T01"} {
		if err := repo.UpsertHour(ctx, appID, repositories.UsageHour{Hour: hour}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.DeleteBefore(ctx, "2026-01-01T00"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.SummarySince(ctx, appID, "0000-00-00T00")
	if err != nil || got.Hours != 2 {
		t.Fatalf("summary after prune = %+v, %v; want 2 hours", got, err)
	}
}

func TestUsageSummaryJSONContract(t *testing.T) {
	b, err := json.Marshal(repositories.UsageSummary{
		Hours:       1,
		CPUP95Milli: 2,
		CPUMaxMilli: 3,
		MemMaxMB:    4,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"hours":1,"cpu_p95_millicores":2,"cpu_max_millicores":3,"memory_max_mib":4}`
	if string(b) != want {
		t.Fatalf("json = %s, want %s", b, want)
	}
}
