package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/deployments/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openDeploymentRepo(t *testing.T) (*repositories.SQLiteRepository, *store.Store, int64, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p, err := st.CreateProject("shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedProjectEnvironments(p.ID); err != nil {
		t.Fatal(err)
	}
	p, err = st.GetProjectByID(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	env, err := st.GetEnvironment(p.ID, p.DefaultEnv)
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateAppInEnv(env.ID, "web", 8080, "web", "")
	if err != nil {
		t.Fatal(err)
	}
	return repositories.NewSQLiteRepository(st.DB()), st, p.ID, a.ID
}

func TestSQLiteDeploymentRepositoryRoundTrip(t *testing.T) {
	repo, st, _, appID := openDeploymentRepo(t)
	ctx := context.Background()
	u, err := st.CreateUser("dev@example.com", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Get(ctx, "missing"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("missing get = %v, want ErrNotFound", err)
	}
	if err := repo.Insert(ctx, repositories.CreateParams{
		ID: "dep1", AppID: appID, Status: "building", ImageRef: "img:1", CreatedBy: u.ID,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, "dep1")
	if err != nil {
		t.Fatal(err)
	}
	if got.AppID != appID || got.Seq != 1 || got.Status != "building" || got.ImageRef != "img:1" ||
		!got.CreatedBy.Valid || got.CreatedBy.Int64 != u.ID || got.RolledBackFrom != "" {
		t.Fatalf("roundtrip = %+v", got)
	}
	if err := repo.SetStatus(ctx, "dep1", "deploying"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetImage(ctx, "dep1", "img:2"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetLog(ctx, "dep1", "/logs/1.log"); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, "dep1")
	if err != nil || got.Status != "deploying" || got.ImageRef != "img:2" || got.LogPath != "/logs/1.log" {
		t.Fatalf("updated = %+v, %v", got, err)
	}
	for _, call := range []func() error{
		func() error { return repo.SetStatus(ctx, "nope", "live") },
		func() error { return repo.SetImage(ctx, "nope", "x") },
		func() error { return repo.SetLog(ctx, "nope", "x") },
	} {
		if err := call(); !errors.Is(err, repositories.ErrNotFound) {
			t.Fatalf("update missing = %v, want ErrNotFound", err)
		}
	}

	if err := repo.InsertRollback(ctx, repositories.CreateParams{
		ID: "rb1", AppID: appID, ImageRef: "img:1", RolledBackFrom: "dep1",
	}); err != nil {
		t.Fatal(err)
	}
	rb, err := repo.Get(ctx, "rb1")
	if err != nil {
		t.Fatal(err)
	}
	if rb.Seq != 2 || rb.Status != "deploying" || rb.RolledBackFrom != "dep1" || rb.CreatedBy.Valid {
		t.Fatalf("rollback = %+v", rb)
	}

	list, err := repo.ListByApp(ctx, appID)
	if err != nil || len(list) != 2 || list[0].ID != "rb1" || list[1].ID != "dep1" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	latest, err := repo.Latest(ctx, appID)
	if err != nil || latest.ID != "rb1" {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	if _, err := repo.LatestLive(ctx, appID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("latest live = %v, want ErrNotFound", err)
	}
	if n, err := repo.CountByApp(ctx, appID); err != nil || n != 2 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestSQLiteDeploymentRepositoryQueries(t *testing.T) {
	repo, st, projectID, appID := openDeploymentRepo(t)
	ctx := context.Background()

	if err := repo.Insert(ctx, repositories.CreateParams{ID: "d1", AppID: appID, Status: "building", ImageRef: "img:1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE deployments SET created_at = datetime('now', '-45 minutes') WHERE id = 'd1'`); err != nil {
		t.Fatal(err)
	}
	if err := repo.Insert(ctx, repositories.CreateParams{ID: "d2", AppID: appID, Status: "live", ImageRef: "img:2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO deployment_outcomes (deploy_id, fail_reason, ready_at) VALUES ('d2', 'boom', '2027-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	stuck, err := repo.Stuck(ctx, 30)
	if err != nil || len(stuck) != 1 || stuck[0].ID != "d1" {
		t.Fatalf("stuck = %+v, %v", stuck, err)
	}
	unfinished, err := repo.Unfinished(ctx)
	if err != nil || len(unfinished) != 1 || unfinished[0].ID != "d1" {
		t.Fatalf("unfinished = %+v, %v", unfinished, err)
	}
	live, err := repo.LatestLive(ctx, appID)
	if err != nil || live.ID != "d2" || live.FailReason != "boom" || live.ReadyAt != "2027-01-01T00:00:00Z" {
		t.Fatalf("latest live = %+v, %v", live, err)
	}
	statuses, err := repo.LatestStatusesForProject(ctx, projectID)
	if err != nil || statuses[appID] != "live" {
		t.Fatalf("statuses = %+v, %v", statuses, err)
	}
}
