package services

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/sutantodadang/luncur/internal/webhooks/repositories"
)

type fakeWebhookRepo struct {
	project     repositories.Project
	app         repositories.App
	latest      repositories.Deployment
	latestErr   error
	secrets     [][]byte
	deliveries  map[string]bool
	deliveryErr error
}

func (f *fakeWebhookRepo) SetSecret(_ context.Context, _ int64, sealed []byte) error {
	f.secrets = append(f.secrets, sealed)
	return nil
}
func (f *fakeWebhookRepo) GetProject(context.Context, string) (repositories.Project, error) {
	if f.project.ID == 0 {
		return repositories.Project{}, repositories.ErrNotFound
	}
	return f.project, nil
}
func (f *fakeWebhookRepo) GetApp(context.Context, int64, string) (repositories.App, error) {
	if f.app.ID == 0 {
		return repositories.App{}, repositories.ErrNotFound
	}
	return f.app, nil
}
func (f *fakeWebhookRepo) LatestDeployment(context.Context, int64) (repositories.Deployment, error) {
	return f.latest, f.latestErr
}
func (f *fakeWebhookRepo) RecordDelivery(_ context.Context, key string) (bool, error) {
	if f.deliveryErr != nil {
		return false, f.deliveryErr
	}
	if f.deliveries == nil {
		f.deliveries = map[string]bool{}
	}
	if f.deliveries[key] {
		return false, nil
	}
	f.deliveries[key] = true
	return true, nil
}

func TestWebhookManageAndSignature(t *testing.T) {
	repo := &fakeWebhookRepo{}
	deployed := false
	svc := NewService(Dependencies{
		Repository:      repo,
		SealerAvailable: func() bool { return true },
		Seal:            func(b []byte) ([]byte, error) { return b, nil },
		Unseal:          func(b []byte) ([]byte, error) { return b, nil },
		DeployGit: func(context.Context, repositories.Project, repositories.App) (repositories.Deployment, error) {
			deployed = true
			return repositories.Deployment{ID: "d1"}, nil
		},
	})
	if svc.Path("p", "a") != "/hooks/apps/p/a" {
		t.Fatal("bad path")
	}
	secret, err := svc.Enable(context.Background(), repositories.App{ID: 1, SourceType: "git"})
	if err != nil || len(secret) != 64 || len(repo.secrets) != 1 {
		t.Fatalf("enable secret=%q err=%v", secret, err)
	}
	if _, err := svc.Enable(context.Background(), repositories.App{ID: 1, SourceType: "addon"}); !errors.Is(err, ErrNotGitApp) {
		t.Fatalf("non-git err=%v", err)
	}
	if !svc.Show(repositories.App{WebhookSecret: []byte("x")}) || svc.Show(repositories.App{}) {
		t.Fatal("show mismatch")
	}
	if err := svc.Disable(context.Background(), repositories.App{ID: 1}); err != nil || repo.secrets[len(repo.secrets)-1] != nil {
		t.Fatalf("disable err=%v", err)
	}

	body := []byte(`{"ref":"refs/heads/main"}`)
	h := http.Header{}
	if VerifyWebhook(h, body, secret) {
		t.Fatal("empty headers accepted")
	}
	h.Set("X-Gitlab-Token", secret)
	if !VerifyWebhook(h, body, secret) {
		t.Fatal("gitlab token rejected")
	}
	h = http.Header{}
	h.Set("X-Hub-Signature-256", "sha256=0000")
	if VerifyWebhook(h, body, secret) {
		t.Fatal("bad sha accepted")
	}

	repo.project = repositories.Project{ID: 1, Name: "p"}
	repo.app = repositories.App{ID: 2, Name: "a", WebhookSecret: []byte(secret)}
	out, err := svc.Trigger(context.Background(), "p", "a", "/hooks/apps/{project}/{app}", h, body)
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("trigger bad sig err=%v out=%+v", err, out)
	}
	h = http.Header{}
	h.Set("X-Gitlab-Token", secret)
	h.Set("X-GitHub-Delivery", "del-1")
	out, err = svc.Trigger(context.Background(), "p", "a", "", h, body)
	if err != nil || out.Kind != "deployment" || out.DeploymentID != "d1" || !deployed {
		t.Fatalf("trigger out=%+v err=%v deployed=%v", out, err, deployed)
	}
	out, err = svc.Trigger(context.Background(), "p", "a", "", h, body)
	if err != nil || out.Kind != "duplicate" {
		t.Fatalf("replay out=%+v err=%v", out, err)
	}
}

func TestWebhookTriggerOutcomes(t *testing.T) {
	repo := &fakeWebhookRepo{
		project: repositories.Project{ID: 1, Name: "p"},
		app:     repositories.App{ID: 2, Name: "a", WebhookSecret: []byte("sec"), GitBranch: "main"},
	}
	svc := NewService(Dependencies{
		Repository:      repo,
		SealerAvailable: func() bool { return true },
		Unseal:          func(b []byte) ([]byte, error) { return b, nil },
		DeployGit: func(context.Context, repositories.Project, repositories.App) (repositories.Deployment, error) {
			return repositories.Deployment{ID: "d"}, nil
		},
	})
	headers := func() http.Header {
		h := http.Header{}
		h.Set("X-Gitlab-Token", "sec")
		return h
	}
	out, err := svc.Trigger(context.Background(), "p", "a", "", headers(), []byte(`{}`))
	if err != nil || out.Kind != "skipped_branch" {
		t.Fatalf("branch out=%+v err=%v", out, err)
	}
	out, err = svc.Trigger(context.Background(), "p", "a", "", headers(), []byte(`{`))
	if !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad json out=%+v err=%v", out, err)
	}
	h := headers()
	h.Set("X-GitHub-Event", "ping")
	out, err = svc.Trigger(context.Background(), "p", "a", "", h, []byte(`{}`))
	if err != nil || out.Kind != "pong" {
		t.Fatalf("ping out=%+v err=%v", out, err)
	}
	repo.app.Ejected = true
	_, err = svc.Trigger(context.Background(), "p", "a", "", headers(), []byte(`{"ref":"refs/heads/main"}`))
	if !errors.Is(err, ErrAppEjected) {
		t.Fatalf("ejected err=%v", err)
	}
	repo.app.Ejected = false
	repo.latest = repositories.Deployment{ID: "build1", Status: "building"}
	out, err = svc.Trigger(context.Background(), "p", "a", "", headers(), []byte(`{"ref":"refs/heads/main"}`))
	if err != nil || out.Kind != "in_progress" || out.DeploymentID != "build1" {
		t.Fatalf("in progress out=%+v err=%v", out, err)
	}
}
