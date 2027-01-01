// Package services contains uptime probing, state machine and incident policy.
package services

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sutantodadang/luncur/internal/uptime/repositories"
)

const (
	downAfter    = 3
	recoverAfter = 2
)

var ErrNotFound = repositories.ErrNotFound

type ProbeResult struct {
	OK        bool
	Code      int
	LatencyMS int
	Err       string
}

type View struct {
	repositories.Check
	Enabled bool               `json:"enabled"`
	URL     string             `json:"url"`
	Stats   repositories.Stats `json:"stats"`
	Days    []repositories.Day `json:"days"`
}

type NotifyEvent struct {
	Event   string
	Project string
	App     string
	Err     string
	Message string
	URL     string
}

type Dependencies struct {
	Repository repositories.Repository
	Probe      func(ctx context.Context, url string) ProbeResult
	PublicURL  func(p repositories.Project, env repositories.Environment, a repositories.App) string
	Notify     func(ev NotifyEvent)
	Now        func() time.Time
}

type Service interface {
	Round(ctx context.Context)
	Rollup(ctx context.Context, now time.Time) error
	View(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, days int) (View, error)
	Set(ctx context.Context, a repositories.App, enabled, external *bool, path *string) error
	ListIncidents(ctx context.Context, projectID int64, limit int) ([]repositories.Incident, error)
	OpenIncident(ctx context.Context, p repositories.Project, title, app, body string) (repositories.Incident, error)
	GetProjectIncident(ctx context.Context, projectID, id int64) (repositories.Incident, error)
	AddIncidentUpdate(ctx context.Context, id int64, body string) error
	ResolveIncident(ctx context.Context, id int64) error
	GetIncident(ctx context.Context, id int64) (repositories.Incident, error)
}

type UptimeService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *UptimeService {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Probe == nil {
		deps.Probe = DefaultProbe
	}
	return &UptimeService{deps: deps}
}

type target struct {
	p     repositories.Project
	env   repositories.Environment
	a     repositories.App
	check repositories.Check
}

func enabled(a repositories.App, c repositories.Check) bool {
	if !c.Stored {
		return !a.Internal
	}
	return c.Enabled
}

func (s *UptimeService) targets(ctx context.Context) []target {
	projects, err := s.deps.Repository.ListProjects(ctx)
	if err != nil {
		return nil
	}
	var out []target
	for _, p := range projects {
		apps, err := s.deps.Repository.ListApps(ctx, p.ID)
		if err != nil {
			continue
		}
		for _, a := range apps {
			if a.Kind != "" && a.Kind != "web" {
				continue
			}
			c, err := s.deps.Repository.GetCheck(ctx, a.ID)
			if err != nil || !enabled(a, c) {
				continue
			}
			status, err := s.deps.Repository.LatestDeploymentStatus(ctx, a.ID)
			if err != nil || (status != "live" && status != "deploying") {
				continue
			}
			env, err := s.deps.Repository.GetEnvironment(ctx, a.EnvironmentID)
			if err != nil {
				continue
			}
			out = append(out, target{p: p, env: env, a: a, check: c})
		}
	}
	return out
}

func (s *UptimeService) url(t target) string {
	path := t.check.Path
	if path == "" {
		path = t.a.HealthPath
	}
	if path == "" {
		path = "/"
	}
	if t.check.External {
		return strings.TrimRight(s.deps.PublicURL(t.p, t.env, t.a), "/") + path
	}
	return "http://" + t.a.Name + "." + t.env.Namespace + ".svc.cluster.local" + path
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func DefaultProbe(ctx context.Context, url string) ProbeResult {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, url, nil)
	if err != nil {
		return ProbeResult{Err: err.Error()}
	}
	req.Header.Set("User-Agent", "luncur-uptime/1")
	resp, err := http.DefaultClient.Do(req)
	lat := int(time.Since(start).Milliseconds())
	if err != nil {
		return ProbeResult{LatencyMS: lat, Err: firstLineOf(err.Error())}
	}
	resp.Body.Close()
	r := ProbeResult{OK: resp.StatusCode < 500, Code: resp.StatusCode, LatencyMS: lat}
	if !r.OK {
		r.Err = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return r
}

func (s *UptimeService) Round(ctx context.Context) {
	targets := s.targets(ctx)
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, t := range targets {
		t := t
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.record(ctx, t, s.deps.Probe(ctx, s.url(t)), s.deps.Now())
		}()
	}
	wg.Wait()
}

func (s *UptimeService) record(ctx context.Context, t target, r ProbeResult, now time.Time) {
	if err := s.deps.Repository.AddSample(ctx, t.a.ID, repositories.Sample{At: now, OK: r.OK, LatencyMS: r.LatencyMS, Code: r.Code}); err != nil {
		log.Printf("uptime %s/%s: record: %v", t.p.Name, t.a.Name, err)
		return
	}
	c := t.check
	c.LastAt = now.UTC().Format(time.RFC3339)
	if r.OK {
		c.OKStreak++
		c.FailStreak = 0
		c.LastError = ""
		if c.State != "down" {
			c.State = "up"
		} else if c.OKStreak >= recoverAfter {
			c.State = "up"
			s.recovered(ctx, t)
		}
	} else {
		c.FailStreak++
		c.OKStreak = 0
		c.LastError = r.Err
		if c.State != "down" && c.FailStreak >= downAfter {
			c.State = "down"
			s.down(ctx, t, r.Err)
		}
	}
	if err := s.deps.Repository.SetCheckState(ctx, c); err != nil {
		log.Printf("uptime %s/%s: state: %v", t.p.Name, t.a.Name, err)
	}
}

func (s *UptimeService) down(ctx context.Context, t target, reason string) {
	if reason == "" {
		reason = "unreachable"
	}
	in, err := s.deps.Repository.OpenIncident(ctx, t.p.ID, t.a.ID, t.a.Name+" is down", true)
	if err == nil {
		if err := s.deps.Repository.AddIncidentUpdate(ctx, in.ID, fmt.Sprintf("%d consecutive checks failed: %s", downAfter, reason)); err != nil {
			log.Printf("uptime %s/%s: incident update: %v", t.p.Name, t.a.Name, err)
		}
	}
	if s.deps.Notify != nil {
		s.deps.Notify(NotifyEvent{Event: "app_down", Project: t.p.Name, App: t.a.Name, Err: reason, URL: s.deps.PublicURL(t.p, t.env, t.a)})
	}
}

func (s *UptimeService) recovered(ctx context.Context, t target) {
	msg := "checks passing again"
	if in, err := s.deps.Repository.OpenAutoIncident(ctx, t.a.ID); err == nil {
		if opened, err := time.ParseInLocation("2006-01-02 15:04:05", in.OpenedAt, time.UTC); err == nil {
			msg = fmt.Sprintf("checks passing again after %s", time.Since(opened).Round(time.Minute))
		}
		if err := s.deps.Repository.AddIncidentUpdate(ctx, in.ID, "Recovered: "+msg); err != nil {
			log.Printf("uptime %s/%s: incident update: %v", t.p.Name, t.a.Name, err)
		}
		if err := s.deps.Repository.ResolveIncident(ctx, in.ID); err != nil {
			log.Printf("uptime %s/%s: resolve incident: %v", t.p.Name, t.a.Name, err)
		}
	}
	if s.deps.Notify != nil {
		s.deps.Notify(NotifyEvent{Event: "app_recovered", Project: t.p.Name, App: t.a.Name, Message: msg})
	}
}

func (s *UptimeService) Rollup(ctx context.Context, now time.Time) error {
	return s.deps.Repository.RollupP95(ctx, now)
}

func (s *UptimeService) View(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, days int) (View, error) {
	c, err := s.deps.Repository.GetCheck(ctx, a.ID)
	if err != nil {
		return View{}, err
	}
	v := View{Check: c, Enabled: enabled(a, c)}
	v.URL = s.url(target{p: p, env: env, a: a, check: c})
	now := s.deps.Now()
	if v.Stats, err = s.deps.Repository.GetStats(ctx, a.ID, now); err != nil {
		return v, err
	}
	v.Days, err = s.deps.Repository.Days(ctx, a.ID, days, now)
	return v, err
}

func (s *UptimeService) Set(ctx context.Context, a repositories.App, enabledPtr, externalPtr *bool, path *string) error {
	if a.Kind != "" && a.Kind != "web" {
		return fmt.Errorf("uptime checks are for web apps")
	}
	c, err := s.deps.Repository.GetCheck(ctx, a.ID)
	if err != nil {
		return err
	}
	c.Enabled = enabled(a, c)
	if enabledPtr != nil {
		c.Enabled = *enabledPtr
	}
	if externalPtr != nil {
		c.External = *externalPtr
	}
	if path != nil {
		c.Path = strings.TrimSpace(*path)
	}
	return s.deps.Repository.SetCheckConfig(ctx, a.ID, c.Enabled, c.External, c.Path)
}

func (s *UptimeService) ListIncidents(ctx context.Context, projectID int64, limit int) ([]repositories.Incident, error) {
	return s.deps.Repository.ListIncidents(ctx, projectID, limit)
}

func (s *UptimeService) OpenIncident(ctx context.Context, p repositories.Project, title, app, body string) (repositories.Incident, error) {
	var appID int64
	if app != "" {
		a, err := s.deps.Repository.GetApp(ctx, p.ID, app)
		if err != nil {
			return repositories.Incident{}, fmt.Errorf("no app %q in %s", app, p.Name)
		}
		appID = a.ID
	}
	in, err := s.deps.Repository.OpenIncident(ctx, p.ID, appID, title, false)
	if err != nil {
		return repositories.Incident{}, err
	}
	if strings.TrimSpace(body) != "" {
		if err := s.deps.Repository.AddIncidentUpdate(ctx, in.ID, body); err != nil {
			return in, err
		}
	}
	return s.deps.Repository.GetIncident(ctx, in.ID)
}

func (s *UptimeService) GetProjectIncident(ctx context.Context, projectID, id int64) (repositories.Incident, error) {
	in, err := s.deps.Repository.GetIncident(ctx, id)
	if err == ErrNotFound || (err == nil && in.ProjectID != projectID) {
		return repositories.Incident{}, ErrNotFound
	}
	if err != nil {
		return repositories.Incident{}, err
	}
	return in, nil
}

func (s *UptimeService) AddIncidentUpdate(ctx context.Context, id int64, body string) error {
	return s.deps.Repository.AddIncidentUpdate(ctx, id, body)
}

func (s *UptimeService) ResolveIncident(ctx context.Context, id int64) error {
	return s.deps.Repository.ResolveIncident(ctx, id)
}

func (s *UptimeService) GetIncident(ctx context.Context, id int64) (repositories.Incident, error) {
	return s.deps.Repository.GetIncident(ctx, id)
}
