package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/statuspages/repositories"
)

type fakeStatusRepo struct {
	page        repositories.StatusPage
	pageErr     error
	project     repositories.Project
	env         repositories.Environment
	apps        map[string]repositories.App
	check       repositories.UptimeCheck
	stats       repositories.UptimeStats
	days        []repositories.UptimeDay
	incidents   []repositories.Incident
	setErr      error
	deleted     bool
	publicReads int
}

func (f *fakeStatusRepo) GetStatusPage(context.Context, int64) (repositories.StatusPage, error) {
	return f.page, f.pageErr
}
func (f *fakeStatusRepo) GetStatusPageBySlug(context.Context, string) (repositories.StatusPage, error) {
	f.publicReads++
	return f.page, f.pageErr
}
func (f *fakeStatusRepo) SetStatusPage(context.Context, repositories.StatusPage) error {
	return f.setErr
}
func (f *fakeStatusRepo) DeleteStatusPage(context.Context, int64) error {
	f.deleted = true
	return nil
}
func (f *fakeStatusRepo) Project(context.Context, int64) (repositories.Project, error) {
	return f.project, nil
}
func (f *fakeStatusRepo) Environment(context.Context, int64, string) (repositories.Environment, error) {
	return f.env, nil
}
func (f *fakeStatusRepo) AppInEnv(_ context.Context, _ int64, name string) (repositories.App, error) {
	if a, ok := f.apps[name]; ok {
		return a, nil
	}
	return repositories.App{}, repositories.ErrNotFound
}
func (f *fakeStatusRepo) UptimeCheck(context.Context, int64) (repositories.UptimeCheck, error) {
	return f.check, nil
}
func (f *fakeStatusRepo) UptimeStats(context.Context, int64, time.Time) (repositories.UptimeStats, error) {
	return f.stats, nil
}
func (f *fakeStatusRepo) UptimeDays(context.Context, int64, int, time.Time) ([]repositories.UptimeDay, error) {
	return f.days, nil
}
func (f *fakeStatusRepo) ListIncidents(context.Context, int64, int) ([]repositories.Incident, error) {
	return f.incidents, nil
}

func TestStatusPageServicePublicViewCacheAndOverall(t *testing.T) {
	repo := &fakeStatusRepo{
		page:      repositories.StatusPage{ProjectID: 1, Slug: "acme", Apps: []string{"web"}, Enabled: true},
		project:   repositories.Project{ID: 1, Name: "shop", DefaultEnv: "prod"},
		env:       repositories.Environment{ID: 2, Name: "prod"},
		apps:      map[string]repositories.App{"web": {ID: 3, Name: "web", Kind: "web"}},
		check:     repositories.UptimeCheck{State: "up", FailStreak: 1},
		stats:     repositories.UptimeStats{Pct90d: 99.5},
		days:      []repositories.UptimeDay{{Day: "2026-12-31", Pct: 100}},
		incidents: []repositories.Incident{{Title: "maint", Status: "open"}},
	}
	svc := NewService(repo)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	v, err := svc.PublicView(context.Background(), "acme")
	if err != nil || v.Overall != "degraded" || len(v.Apps) != 1 || v.Apps[0].State != "degraded" || v.Apps[0].Pct90d != 99.5 || len(v.Incidents) != 1 {
		t.Fatalf("view = %+v err=%v", v, err)
	}
	if _, err := svc.PublicView(context.Background(), "acme"); err != nil || repo.publicReads != 1 {
		t.Fatalf("cache miss/re-read: reads=%d err=%v", repo.publicReads, err)
	}
	svc.Invalidate()
	if _, err := svc.PublicView(context.Background(), "acme"); err != nil || repo.publicReads != 2 {
		t.Fatalf("invalidate did not clear cache: reads=%d err=%v", repo.publicReads, err)
	}
	repo.page.Enabled = false
	svc.Invalidate()
	if _, err := svc.PublicView(context.Background(), "acme"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled page err = %v", err)
	}
}

func TestStatusPageServiceSetValidationAndDelete(t *testing.T) {
	repo := &fakeStatusRepo{
		project: repositories.Project{ID: 1, Name: "shop", DefaultEnv: "prod"},
		env:     repositories.Environment{ID: 2, Name: "prod"},
		apps: map[string]repositories.App{
			"web": {ID: 3, Name: "web", Kind: "web"},
			"job": {ID: 4, Name: "job", Kind: "worker"},
		},
	}
	svc := NewService(repo)
	project := repo.project
	if _, err := svc.Set(context.Background(), project, "", "Shop", []string{"web"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(context.Background(), project, "x", "t", []string{"nope"}, true); err == nil {
		t.Fatal("unknown app accepted")
	}
	if _, err := svc.Set(context.Background(), project, "x", "t", []string{"job"}, true); err == nil {
		t.Fatal("worker app accepted")
	}
	repo.setErr = repositories.ErrSlugTaken
	if _, err := svc.Set(context.Background(), project, "dup", "t", nil, true); !errors.Is(err, ErrSlugTaken) {
		t.Fatalf("taken slug error = %v", err)
	}
	if err := svc.Delete(context.Background(), 1); err != nil || !repo.deleted {
		t.Fatalf("delete err=%v deleted=%v", err, repo.deleted)
	}
}
