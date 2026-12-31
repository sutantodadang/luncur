package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/templates"
	"github.com/sutantodadang/luncur/internal/templates/repositories"
)

type fakeTemplateRepo struct {
	exists       bool
	createdApp   string
	healthPath   string
	resources    [2]int64
	volumePath   string
	image        string
	deploymentID string
	err          error
}

func (f *fakeTemplateRepo) AppExists(context.Context, int64, string) (bool, error) {
	return f.exists, nil
}
func (f *fakeTemplateRepo) CreateApp(_ context.Context, _ int64, name string, _ int) (repositories.App, error) {
	if f.err != nil {
		return repositories.App{}, f.err
	}
	f.createdApp = name
	return repositories.App{ID: 1, Name: name}, nil
}
func (f *fakeTemplateRepo) SetHealthPath(_ context.Context, _ int64, path string) error {
	f.healthPath = path
	return nil
}
func (f *fakeTemplateRepo) SetResources(_ context.Context, _ int64, cpu, mem int64) error {
	f.resources = [2]int64{cpu, mem}
	return nil
}
func (f *fakeTemplateRepo) AddVolume(_ context.Context, _ int64, _ string, path string, _ int) error {
	f.volumePath = path
	return nil
}
func (f *fakeTemplateRepo) CreateDeployment(_ context.Context, _ int64, image string, _ int64) (repositories.Deployment, error) {
	f.image = image
	return repositories.Deployment{ID: "dep-1", Seq: 1}, nil
}

func TestTemplateInstallStepsAndDefer(t *testing.T) {
	repo := &fakeTemplateRepo{}
	deployed := make(chan string, 1)
	var gotEnv map[string]string
	svc := NewService(Dependencies{
		Repository:      repo,
		SealerAvailable: func() bool { return true },
		CreateAddon: func(context.Context, repositories.Project, repositories.Environment, string, string, int, string) (repositories.Addon, error) {
			return repositories.Addon{ID: 2, Type: "postgres", Name: "web-db", Creds: repositories.Credentials{User: "u", Password: "p", DB: "app", URL: "postgresql://u:p@web-db.ns:5432/app"}}, nil
		},
		SetEnvBulk: func(_ context.Context, _ repositories.Project, _ repositories.Environment, _ repositories.App, vars map[string]string) error {
			gotEnv = vars
			return nil
		},
		AppURL:  func(repositories.App, string, string) string { return "http://web.example" },
		HostFor: func(string, string, string) string { return "web.example" },
		StatefulSetReady: func(context.Context, string, string) (bool, error) {
			return true, nil
		},
		BuildLogf: func(repositories.Deployment, string, ...any) {},
		ApplyImageDeploy: func(_ context.Context, _ repositories.Project, _ repositories.Environment, a repositories.App, _ repositories.Deployment, image string) error {
			deployed <- a.Name + "@" + image
			return nil
		},
		ParseCPU:    func(string) (int64, error) { return 100, nil },
		ParseMemory: func(string) (int64, error) { return 256, nil },
		AddonWait:   func() time.Duration { return time.Second },
		AddonPoll:   func() time.Duration { return time.Millisecond },
	})
	tpl := templates.Template{
		Name:    "demo",
		App:     templates.App{Image: "demo:1", Port: 8080, HealthPath: "/healthz", CPU: "100m", Memory: "256Mi"},
		Volumes: []templates.Volume{{Name: "data", Path: "/data", SizeGB: 1}},
		Addons:  []templates.Addon{{Key: "db", Type: "postgres"}},
		Env:     map[string]string{"DB_URL": "${addon.db.url}"},
	}
	res, err := svc.Install(context.Background(), repositories.Project{ID: 1, Name: "p", DefaultEnv: "prod"}, repositories.Environment{ID: 2, Name: "prod", Namespace: "ns"}, repositories.User{ID: 7}, tpl, "web", map[string]string{"EXTRA": "1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.App != "web" || res.DeployID != "dep-1" || res.Seq != 1 || len(res.Steps) != 7 {
		t.Fatalf("result = %+v", res)
	}
	if repo.createdApp != "web" || repo.healthPath != "/healthz" || repo.resources != [2]int64{100, 256} || repo.volumePath != "/data" || repo.image != "demo:1" {
		t.Fatalf("repo calls = %+v", repo)
	}
	if gotEnv["DB_URL"] != "postgresql://u:p@web-db.ns:5432/app" || gotEnv["EXTRA"] != "1" {
		t.Fatalf("env = %v", gotEnv)
	}
	select {
	case got := <-deployed:
		if got != "web@demo:1" {
			t.Fatalf("deployed = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("deferred deploy did not run")
	}

	repo.exists = true
	if _, err := svc.Install(context.Background(), repositories.Project{ID: 1}, repositories.Environment{ID: 2}, repositories.User{ID: 7}, tpl, "web", nil); !errors.Is(err, ErrAppExists) {
		t.Fatalf("exists err = %v", err)
	}
}
