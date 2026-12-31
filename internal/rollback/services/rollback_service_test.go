package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/rollback/repositories"
)

type fakeRollbackRepo struct {
	deployments map[string]repositories.Deployment
	history     []repositories.Deployment
	created     repositories.Deployment
	createdFrom string
	createdUser int64
}

func (f *fakeRollbackRepo) GetDeployment(_ context.Context, id string) (repositories.Deployment, error) {
	if d, ok := f.deployments[id]; ok {
		return d, nil
	}
	return repositories.Deployment{}, repositories.ErrNotFound
}
func (f *fakeRollbackRepo) LatestDeployment(context.Context, int64) (repositories.Deployment, error) {
	if len(f.history) == 0 {
		return repositories.Deployment{}, repositories.ErrNotFound
	}
	return f.history[0], nil
}
func (f *fakeRollbackRepo) ListDeployments(context.Context, int64) ([]repositories.Deployment, error) {
	return f.history, nil
}
func (f *fakeRollbackRepo) CreateRollbackDeployment(_ context.Context, appID int64, imageRef string, createdBy int64, rolledBackFrom string) (repositories.Deployment, error) {
	f.created = repositories.Deployment{ID: "rb1", AppID: appID, Seq: 3, Status: "deploying", ImageRef: imageRef, RolledBackFrom: rolledBackFrom}
	f.createdFrom = rolledBackFrom
	f.createdUser = createdBy
	if f.deployments == nil {
		f.deployments = map[string]repositories.Deployment{}
	}
	f.deployments["rb1"] = f.created
	return f.created, nil
}

func TestRollbackTargetImageCheckAndApply(t *testing.T) {
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proj/web/manifests/1") {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer reg.Close()
	host := strings.TrimPrefix(reg.URL, "http://")
	repo := &fakeRollbackRepo{
		deployments: map[string]repositories.Deployment{
			"d1": {ID: "d1", AppID: 10, Seq: 1, Status: "live", ImageRef: host + "/proj/web:1"},
		},
		history: []repositories.Deployment{
			{ID: "d2", AppID: 10, Seq: 2, Status: "live", ImageRef: host + "/proj/web:2"},
			{ID: "d1", AppID: 10, Seq: 1, Status: "live", ImageRef: host + "/proj/web:1"},
		},
	}
	applied := false
	svc := NewService(Dependencies{
		Repository: repo, RegistryHost: host,
		Apply: func(_ context.Context, _ repositories.Project, _ repositories.Environment, _ repositories.App, d repositories.Deployment, image string) error {
			applied = true
			cur := repo.deployments[d.ID]
			cur.Status = "live"
			repo.deployments[d.ID] = cur
			return nil
		},
	})
	d, err := svc.Rollback(context.Background(), repositories.Project{ID: 1, Name: "p"}, repositories.Environment{ID: 2}, repositories.App{ID: 10}, 77, "")
	if err != nil {
		t.Fatal(err)
	}
	if !applied || d.Status != "live" || repo.createdFrom != "d1" || repo.created.ImageRef != host+"/proj/web:1" || repo.createdUser != 77 {
		t.Fatalf("d=%+v applied=%v from=%s user=%d", d, applied, repo.createdFrom, repo.createdUser)
	}

	if _, err := svc.Rollback(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10, Ejected: true}, 1, ""); !errors.Is(err, ErrAppEjected) {
		t.Fatalf("ejected err=%v", err)
	}
	if _, err := svc.Rollback(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err=%v", err)
	}
	repo.deployments["badimg"] = repositories.Deployment{ID: "badimg", AppID: 10, Status: "live", ImageRef: host + "/proj/web:9"}
	_, err = svc.Rollback(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1, "badimg")
	var missing *ImageMissingError
	if !errors.As(err, &missing) || !strings.Contains(missing.Error(), "proj/web:9") {
		t.Fatalf("image missing err=%v", err)
	}
	repo.history = repo.history[:1]
	if _, err := svc.Rollback(context.Background(), repositories.Project{}, repositories.Environment{}, repositories.App{ID: 10}, 1, ""); !errors.Is(err, ErrNoRollbackTarget) {
		t.Fatalf("no target err=%v", err)
	}
}
