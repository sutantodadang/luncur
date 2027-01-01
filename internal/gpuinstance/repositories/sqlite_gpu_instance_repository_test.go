package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/gpuinstance/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func openTestRepo(t *testing.T) *repositories.SQLiteRepository {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return repositories.NewSQLiteRepository(st.DB())
}

func TestSQLiteRepositoryRoundTrip(t *testing.T) {
	repo := openTestRepo(t)
	ctx := context.Background()

	g, err := repo.Create(ctx, "vastai", "computeinstance-abc123", "luncur-gpu-1", "RTX 4090", 1, "renting")
	if err != nil {
		t.Fatal(err)
	}
	if g.ID == 0 || g.Provider != "vastai" || g.ExternalRef != "computeinstance-abc123" ||
		g.Label != "luncur-gpu-1" || g.GPUName != "RTX 4090" || g.NumGPUs != 1 ||
		g.Status != "renting" || g.CreatedAt == "" {
		t.Fatalf("created = %+v", g)
	}

	got, err := repo.Get(ctx, g.ID)
	if err != nil || got != g {
		t.Fatalf("get = %+v, %v; want %+v", got, err, g)
	}

	g2, err := repo.Create(ctx, "nebius", "computeinstance-xyz", "luncur-gpu-2", "H100", 2, "active")
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != g2.ID || list[1].ID != g.ID {
		t.Fatalf("list = %+v", list)
	}
}

func TestSQLiteRepositoryMarkDestroyed(t *testing.T) {
	repo := openTestRepo(t)
	ctx := context.Background()

	g, err := repo.Create(ctx, "vastai", "777", "luncur-gpu-1", "RTX 4090", 1, "active")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkDestroyed(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, g.ID)
	if err != nil || got.Status != "destroyed" {
		t.Fatalf("destroyed get = %+v, %v", got, err)
	}
	list, err := repo.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("destroyed instance still listed: %+v", list)
	}
	if err := repo.MarkDestroyed(ctx, 9999); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestSQLiteRepositoryNotFoundAndInsertError(t *testing.T) {
	repo := openTestRepo(t)
	ctx := context.Background()

	if _, err := repo.Get(ctx, 12345); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("get missing = %v, want ErrNotFound", err)
	}
	_, err := repo.Create(ctx, "vastai", "1", "luncur-gpu-1", "RTX 4090", 1, "bogus")
	if err == nil || !strings.HasPrefix(err.Error(), "insert gpu instance: ") {
		t.Fatalf("insert error = %v, want insert gpu instance prefix", err)
	}
}
