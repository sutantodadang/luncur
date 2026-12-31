// Package services contains status page view, cache and management policy.
package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sutantodadang/luncur/internal/statuspages/repositories"
)

var (
	ErrNotFound  = errors.New("status page not found")
	ErrSlugTaken = errors.New("status page slug is already in use")
)

type PublicApp struct {
	Name   string                   `json:"name"`
	State  string                   `json:"state"`
	Pct90d float64                  `json:"uptime_90d"`
	Days   []repositories.UptimeDay `json:"days"`
}

type PublicIncident struct {
	Title      string                        `json:"title"`
	Status     string                        `json:"status"`
	App        string                        `json:"app,omitempty"`
	OpenedAt   string                        `json:"opened_at"`
	ResolvedAt string                        `json:"resolved_at,omitempty"`
	Updates    []repositories.IncidentUpdate `json:"updates,omitempty"`
}

type PublicStatus struct {
	Title     string           `json:"title"`
	Overall   string           `json:"overall"`
	Apps      []PublicApp      `json:"apps"`
	Incidents []PublicIncident `json:"incidents"`
	Updated   string           `json:"updated_at"`
}

const statusCacheTTL = 30 * time.Second

type cacheEntry struct {
	at   time.Time
	view PublicStatus
}

type StatusPageService interface {
	PublicView(ctx context.Context, slug string) (PublicStatus, error)
	Get(ctx context.Context, projectID int64) (repositories.StatusPage, error)
	Set(ctx context.Context, project repositories.Project, slug, title string, apps []string, enabled bool) (repositories.StatusPage, error)
	Delete(ctx context.Context, projectID int64) error
	Invalidate()
}

type Service struct {
	repo  repositories.Repository
	mu    sync.Mutex
	cache map[string]cacheEntry
	now   func() time.Time
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

func (s *Service) Invalidate() {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}

func (s *Service) PublicView(ctx context.Context, slug string) (PublicStatus, error) {
	s.mu.Lock()
	if e, ok := s.cache[slug]; ok && s.now().Sub(e.at) < statusCacheTTL {
		s.mu.Unlock()
		return e.view, nil
	}
	s.mu.Unlock()

	sp, err := s.repo.GetStatusPageBySlug(ctx, slug)
	if err != nil || !sp.Enabled {
		return PublicStatus{}, ErrNotFound
	}
	p, err := s.repo.Project(ctx, sp.ProjectID)
	if err != nil {
		return PublicStatus{}, err
	}
	v := PublicStatus{Title: sp.Title, Overall: "operational", Updated: s.now().UTC().Format(time.RFC3339)}
	if v.Title == "" {
		v.Title = p.Name
	}
	env, err := s.repo.Environment(ctx, p.ID, p.DefaultEnv)
	if err != nil {
		return PublicStatus{}, err
	}
	for _, name := range sp.Apps {
		a, err := s.repo.AppInEnv(ctx, env.ID, name)
		if err != nil {
			continue
		}
		c, _ := s.repo.UptimeCheck(ctx, a.ID)
		stats, _ := s.repo.UptimeStats(ctx, a.ID, s.now())
		days, _ := s.repo.UptimeDays(ctx, a.ID, 90, s.now())
		pa := PublicApp{Name: a.Name, State: "unknown", Pct90d: stats.Pct90d, Days: days}
		switch {
		case c.State == "down":
			pa.State = "down"
		case c.State == "up" && c.FailStreak > 0:
			pa.State = "degraded"
		case c.State == "up":
			pa.State = "operational"
		}
		v.Apps = append(v.Apps, pa)
		switch {
		case pa.State == "down":
			v.Overall = "down"
		case pa.State == "degraded" && v.Overall == "operational":
			v.Overall = "degraded"
		}
	}
	incidents, _ := s.repo.ListIncidents(ctx, p.ID, 10)
	published := map[string]bool{}
	for _, n := range sp.Apps {
		published[n] = true
	}
	cutoff := s.now().UTC().AddDate(0, 0, -14).Format("2006-01-02")
	for _, in := range incidents {
		if in.App != "" && !published[in.App] {
			continue
		}
		if in.Status == "resolved" && in.ResolvedAt < cutoff {
			continue
		}
		v.Incidents = append(v.Incidents, PublicIncident{
			Title: in.Title, Status: in.Status, App: in.App,
			OpenedAt: in.OpenedAt, ResolvedAt: in.ResolvedAt, Updates: in.Updates,
		})
		if in.Status == "open" && v.Overall == "operational" {
			v.Overall = "degraded"
		}
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cacheEntry{}
	}
	s.cache[slug] = cacheEntry{at: s.now(), view: v}
	s.mu.Unlock()
	return v, nil
}

func (s *Service) Get(ctx context.Context, projectID int64) (repositories.StatusPage, error) {
	sp, err := s.repo.GetStatusPage(ctx, projectID)
	if errors.Is(err, repositories.ErrNotFound) {
		return repositories.StatusPage{}, ErrNotFound
	}
	return sp, err
}

func (s *Service) Set(ctx context.Context, project repositories.Project, slug, title string, apps []string, enabled bool) (repositories.StatusPage, error) {
	env, err := s.repo.Environment(ctx, project.ID, project.DefaultEnv)
	if err != nil {
		return repositories.StatusPage{}, err
	}
	var clean []string
	for _, name := range apps {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		a, err := s.repo.AppInEnv(ctx, env.ID, name)
		if err != nil {
			return repositories.StatusPage{}, fmt.Errorf("no app %q in %s/%s", name, project.Name, env.Name)
		}
		if a.Kind != "" && a.Kind != "web" {
			return repositories.StatusPage{}, fmt.Errorf("%s is a %s app; status pages show web apps", name, a.Kind)
		}
		clean = append(clean, name)
	}
	if slug == "" {
		slug = project.Name
	}
	sp := repositories.StatusPage{ProjectID: project.ID, Slug: slug, Title: strings.TrimSpace(title), Apps: clean, Enabled: enabled}
	if err := s.repo.SetStatusPage(ctx, sp); err != nil {
		if errors.Is(err, repositories.ErrSlugTaken) {
			return repositories.StatusPage{}, ErrSlugTaken
		}
		return repositories.StatusPage{}, err
	}
	s.Invalidate()
	return sp, nil
}

func (s *Service) Delete(ctx context.Context, projectID int64) error {
	if err := s.repo.DeleteStatusPage(ctx, projectID); err != nil {
		return err
	}
	s.Invalidate()
	return nil
}
