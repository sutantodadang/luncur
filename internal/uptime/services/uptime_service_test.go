package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/uptime/repositories"
)

type fakeUptimeRepo struct {
	checks    map[int64]repositories.Check
	incidents map[int64]repositories.Incident
	nextID    int64
	projects  []repositories.Project
	apps      []repositories.App
	status    string
	env       repositories.Environment
}

func (f *fakeUptimeRepo) ListProjects(context.Context) ([]repositories.Project, error) {
	return f.projects, nil
}
func (f *fakeUptimeRepo) ListApps(context.Context, int64) ([]repositories.App, error) {
	return f.apps, nil
}
func (f *fakeUptimeRepo) GetApp(_ context.Context, _ int64, name string) (repositories.App, error) {
	for _, a := range f.apps {
		if a.Name == name {
			return a, nil
		}
	}
	return repositories.App{}, repositories.ErrNotFound
}
func (f *fakeUptimeRepo) GetEnvironment(context.Context, int64) (repositories.Environment, error) {
	return f.env, nil
}
func (f *fakeUptimeRepo) GetCheck(_ context.Context, appID int64) (repositories.Check, error) {
	if c, ok := f.checks[appID]; ok {
		return c, nil
	}
	return repositories.Check{AppID: appID, Enabled: true, State: "unknown"}, nil
}
func (f *fakeUptimeRepo) LatestDeploymentStatus(context.Context, int64) (string, error) {
	return f.status, nil
}
func (f *fakeUptimeRepo) AddSample(context.Context, int64, repositories.Sample) error { return nil }
func (f *fakeUptimeRepo) SetCheckState(_ context.Context, c repositories.Check) error {
	if f.checks == nil {
		f.checks = map[int64]repositories.Check{}
	}
	c.Stored = true
	f.checks[c.AppID] = c
	return nil
}
func (f *fakeUptimeRepo) SetCheckConfig(_ context.Context, appID int64, enabled, external bool, path string) error {
	if f.checks == nil {
		f.checks = map[int64]repositories.Check{}
	}
	c := f.checks[appID]
	c.AppID, c.Enabled, c.External, c.Path, c.Stored = appID, enabled, external, path, true
	f.checks[appID] = c
	return nil
}
func (f *fakeUptimeRepo) GetStats(context.Context, int64, time.Time) (repositories.Stats, error) {
	return repositories.Stats{}, nil
}
func (f *fakeUptimeRepo) Days(context.Context, int64, int, time.Time) ([]repositories.Day, error) {
	return nil, nil
}
func (f *fakeUptimeRepo) RollupP95(context.Context, time.Time) error { return nil }
func (f *fakeUptimeRepo) OpenIncident(_ context.Context, projectID, appID int64, title string, auto bool) (repositories.Incident, error) {
	f.nextID++
	in := repositories.Incident{ID: f.nextID, ProjectID: projectID, AppID: appID, Title: title, Status: "open", Auto: auto, OpenedAt: "2026-01-01 00:00:00"}
	if f.incidents == nil {
		f.incidents = map[int64]repositories.Incident{}
	}
	f.incidents[in.ID] = in
	return in, nil
}
func (f *fakeUptimeRepo) GetIncident(_ context.Context, id int64) (repositories.Incident, error) {
	if in, ok := f.incidents[id]; ok {
		return in, nil
	}
	return repositories.Incident{}, repositories.ErrNotFound
}
func (f *fakeUptimeRepo) ListIncidents(context.Context, int64, int) ([]repositories.Incident, error) {
	var out []repositories.Incident
	for _, in := range f.incidents {
		out = append(out, in)
	}
	return out, nil
}
func (f *fakeUptimeRepo) OpenAutoIncident(_ context.Context, appID int64) (repositories.Incident, error) {
	for _, in := range f.incidents {
		if in.AppID == appID && in.Auto && in.Status == "open" {
			return in, nil
		}
	}
	return repositories.Incident{}, repositories.ErrNotFound
}
func (f *fakeUptimeRepo) AddIncidentUpdate(context.Context, int64, string) error { return nil }
func (f *fakeUptimeRepo) ResolveIncident(_ context.Context, id int64) error {
	in := f.incidents[id]
	in.Status = "resolved"
	f.incidents[id] = in
	return nil
}

func TestUptimeStateMachineAndIncidents(t *testing.T) {
	repo := &fakeUptimeRepo{
		projects: []repositories.Project{{ID: 1, Name: "p", DefaultEnv: "prod"}},
		apps:     []repositories.App{{ID: 2, Name: "a", Kind: "web", EnvironmentID: 3}},
		env:      repositories.Environment{ID: 3, Name: "prod", Namespace: "ns"},
		status:   "live",
	}
	probeOK := false
	var events []NotifyEvent
	svc := NewService(Dependencies{
		Repository: repo,
		Probe:      func(context.Context, string) ProbeResult { return ProbeResult{OK: probeOK, Err: "refused"} },
		PublicURL:  func(repositories.Project, repositories.Environment, repositories.App) string { return "http://a" },
		Notify:     func(ev NotifyEvent) { events = append(events, ev) },
		Now:        func() time.Time { return time.Unix(0, 0) },
	})
	for i := 0; i < 3; i++ {
		svc.Round(context.Background())
	}
	if len(events) != 1 || events[0].Event != "app_down" || events[0].Err != "refused" {
		t.Fatalf("down events = %+v", events)
	}
	if c := repo.checks[2]; c.State != "down" || c.FailStreak != 3 {
		t.Fatalf("down check = %+v", c)
	}
	probeOK = true
	for i := 0; i < 2; i++ {
		svc.Round(context.Background())
	}
	if len(events) != 2 || events[1].Event != "app_recovered" {
		t.Fatalf("recover events = %+v", events)
	}
	if c := repo.checks[2]; c.State != "up" || c.OKStreak != 2 {
		t.Fatalf("up check = %+v", c)
	}

	on := true
	if err := svc.Set(context.Background(), repositories.App{ID: 2, Kind: "web"}, &on, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.Set(context.Background(), repositories.App{ID: 2, Kind: "job"}, &on, nil, nil); err == nil {
		t.Fatal("non-web accepted")
	}
	if _, err := svc.OpenIncident(context.Background(), repositories.Project{ID: 1, Name: "p"}, "title", "missing", ""); err == nil {
		t.Fatal("missing app accepted")
	}
	in, err := svc.OpenIncident(context.Background(), repositories.Project{ID: 1, Name: "p"}, "title", "a", "")
	if err != nil || in.ID == 0 {
		t.Fatalf("open incident in=%+v err=%v", in, err)
	}
	if _, err := svc.GetProjectIncident(context.Background(), 99, in.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong project err=%v", err)
	}
}
