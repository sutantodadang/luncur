package repositories_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sutantodadang/luncur/internal/projects3/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestSQLiteProjectS3RepositoryRoundTrip(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p, err := st.CreateProject("mlp")
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewSQLiteRepository(st.DB())
	ctx := context.Background()

	if _, err := repo.Get(ctx, p.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("unset get = %v, want ErrNotFound", err)
	}
	cfg := repositories.ProjectS3{
		ProjectID: p.ID, Endpoint: "https://s3.example.com", Region: "eu-1",
		Bucket: "models", AccessKeyEnc: []byte("ak"), SecretKeyEnc: []byte("sk"),
	}
	if err := repo.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Endpoint != cfg.Endpoint || got.Region != "eu-1" || got.Bucket != "models" ||
		string(got.AccessKeyEnc) != "ak" || string(got.SecretKeyEnc) != "sk" {
		t.Fatalf("roundtrip = %+v", got)
	}

	cfg.Bucket = "artifacts"
	if err := repo.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, p.ID)
	if err != nil || got.Bucket != "artifacts" {
		t.Fatalf("upsert = %+v, %v", got, err)
	}

	if err := repo.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, p.ID); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}
