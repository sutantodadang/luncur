package repositories_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/aiusage/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestSQLiteRepositoryRoundTrip(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	u, err := st.CreateUser("a@b.co", "pw-123456", "member")
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if err := repo.AddUsage(ctx, "2026-01-10", u.ID, "chat", 100, 20); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.AddUsage(ctx, "2026-01-10", 0, "notify", 5, 5); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddUsage(ctx, "2026-01-09", 0, "notify", 1, 1); err != nil {
		t.Fatal(err)
	}

	n, err := repo.TokensForDay(ctx, "2026-01-10")
	if err != nil || n != 250 {
		t.Fatalf("tokens = %d, %v; want 250", n, err)
	}
	rows, err := repo.ListSince(ctx, "2026-01-10")
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	if rows[0].Day != "2026-01-10" || rows[0].UserEmail != "a@b.co" || rows[0].Workflow != "chat" ||
		rows[0].Requests != 2 || rows[0].InputTokens != 200 || rows[0].OutputTokens != 40 {
		t.Fatalf("chat row = %+v", rows[0])
	}
	if rows[1].Workflow != "notify" || rows[1].UserEmail != "" {
		t.Fatalf("notify row = %+v", rows[1])
	}
	all, err := repo.ListSince(ctx, "2026-01-09")
	if err != nil || len(all) != 3 || all[2].Day != "2026-01-09" {
		t.Fatalf("all rows = %+v, %v", all, err)
	}
}
