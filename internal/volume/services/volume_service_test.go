package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/volume/repositories"
)

type fakeRepo struct {
	volumes   []repositories.Volume
	listErr   error
	insertErr error
	updateErr error
	deleteErr error

	insertID   int64
	insertName string
	insertPath string
	insertSize int

	updateName string
	updatePath string
	updateSize int

	deleteName string
}

func (f *fakeRepo) ListByApp(_ context.Context, appID int64) ([]repositories.Volume, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []repositories.Volume
	for _, v := range f.volumes {
		if v.AppID == appID {
			out = append(out, v)
		}
	}
	return out, nil
}

func (f *fakeRepo) Insert(_ context.Context, appID int64, name, path string, sizeGB int) (int64, error) {
	f.insertName, f.insertPath, f.insertSize = name, path, sizeGB
	if f.insertErr != nil {
		return 0, f.insertErr
	}
	id := f.insertID
	if id == 0 {
		id = int64(len(f.volumes) + 1)
	}
	f.volumes = append(f.volumes, repositories.Volume{ID: id, AppID: appID, Name: name, Path: path, SizeGB: sizeGB})
	return id, nil
}

func (f *fakeRepo) Update(_ context.Context, appID int64, name, path string, sizeGB int) error {
	f.updateName, f.updatePath, f.updateSize = name, path, sizeGB
	return f.updateErr
}

func (f *fakeRepo) Delete(_ context.Context, appID int64, name string) error {
	f.deleteName = name
	if f.deleteErr != nil {
		return f.deleteErr
	}
	for i, v := range f.volumes {
		if v.AppID == appID && v.Name == name {
			f.volumes = append(f.volumes[:i], f.volumes[i+1:]...)
			return nil
		}
	}
	return repositories.ErrNotFound
}

func TestAddDefaultsNameAndCreates(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo)
	v, err := svc.Add(context.Background(), 7, "", "/var/lib/postgres", 5)
	if err != nil {
		t.Fatal(err)
	}
	if v.ID == 0 || v.AppID != 7 || v.Name != "postgres" || v.Path != "/var/lib/postgres" || v.SizeGB != 5 {
		t.Fatalf("added = %+v", v)
	}
	if repo.insertName != "postgres" || repo.insertPath != "/var/lib/postgres" || repo.insertSize != 5 {
		t.Fatalf("insert args = %q %q %d", repo.insertName, repo.insertPath, repo.insertSize)
	}
}

func TestAddValidationErrors(t *testing.T) {
	cases := []struct {
		name, path string
		size       int
		want       string
	}{
		{"", "relative/path", 5, "volume path must be absolute (start with '/'), got \"relative/path\""},
		{"", "/" + strings.Repeat("a", 260), 5, "volume path must be at most 256 characters"},
		{"", "/bad path", 5, "volume path must not contain whitespace or control characters"},
		{"", "/data\x7f", 5, "volume path must not contain whitespace or control characters"},
		{"Bad_Name", "/data", 5, "invalid volume name \"Bad_Name\""},
		{"", "/data", 0, "volume size must be 1-1000 GB, got 0"},
		{"", "/data", 1001, "volume size must be 1-1000 GB, got 1001"},
	}
	for _, c := range cases {
		repo := &fakeRepo{}
		_, err := NewService(repo).Add(context.Background(), 1, c.name, c.path, c.size)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("case %+v: want *ValidationError, got %T: %v", c, err, err)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("case %+v: err = %q, want contains %q", c, err, c.want)
		}
		if repo.insertName != "" {
			t.Fatalf("case %+v: insert called despite validation error", c)
		}
	}
}

func TestAddCollisions(t *testing.T) {
	repo := &fakeRepo{volumes: []repositories.Volume{{AppID: 1, Name: "data", Path: "/data"}}}
	svc := NewService(repo)

	if _, err := svc.Add(context.Background(), 1, "data", "/other", 5); err == nil || err.Error() != `volume name "data" is already in use` {
		t.Fatalf("name collision err = %v", err)
	}
	if _, err := svc.Add(context.Background(), 1, "other", "/data", 5); err == nil || err.Error() != `volume path "/data" is already in use` {
		t.Fatalf("path collision err = %v", err)
	}
}

func TestUpdateInPlaceAndCollisions(t *testing.T) {
	repo := &fakeRepo{volumes: []repositories.Volume{
		{ID: 1, AppID: 1, Name: "data", Path: "/data", SizeGB: 10, CreatedAt: "t0"},
		{ID: 2, AppID: 1, Name: "other", Path: "/other", SizeGB: 5, CreatedAt: "t1"},
	}}
	svc := NewService(repo)
	updated, err := svc.Update(context.Background(), 1, "data", "/var/lib/data", 20)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != 1 || updated.Name != "data" || updated.Path != "/var/lib/data" || updated.SizeGB != 20 || updated.CreatedAt != "t0" {
		t.Fatalf("updated = %+v", updated)
	}
	if repo.updateName != "data" || repo.updatePath != "/var/lib/data" || repo.updateSize != 20 {
		t.Fatalf("update args = %q %q %d", repo.updateName, repo.updatePath, repo.updateSize)
	}
	if _, err := svc.Update(context.Background(), 1, "missing", "/x", 5); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("update missing = %v, want ErrNotFound", err)
	}
	if _, err := svc.Update(context.Background(), 1, "data", "/other", 5); err == nil || err.Error() != `volume path "/other" is already in use` {
		t.Fatalf("path collision err = %v", err)
	}
	if _, err := svc.Update(context.Background(), 1, "data", "/ok", 0); err == nil {
		t.Fatal("update accepted invalid size")
	}
}

func TestServiceErrorsPropagateAndWrap(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()

	if _, err := NewService(&fakeRepo{listErr: boom}).Add(ctx, 1, "a", "/a", 5); !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "list volumes: ") {
		t.Fatalf("add list err = %v", err)
	}
	if _, err := NewService(&fakeRepo{insertErr: boom}).Add(ctx, 1, "a", "/a", 5); !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "insert volume: ") {
		t.Fatalf("add insert err = %v", err)
	}
	repo := &fakeRepo{volumes: []repositories.Volume{{AppID: 1, Name: "a", Path: "/a"}}, updateErr: boom}
	if _, err := NewService(repo).Update(ctx, 1, "a", "/b", 5); !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "update volume: ") {
		t.Fatalf("update err = %v", err)
	}
	if _, err := NewService(&fakeRepo{listErr: boom}).Update(ctx, 1, "a", "/a", 5); !errors.Is(err, boom) {
		t.Fatalf("update list err = %v", err)
	}
	if err := NewService(&fakeRepo{deleteErr: boom}).Delete(ctx, 1, "a"); !errors.Is(err, boom) {
		t.Fatalf("delete err = %v", err)
	}
	list, err := NewService(&fakeRepo{volumes: []repositories.Volume{{AppID: 1, Name: "a"}}}).List(ctx, 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
}
