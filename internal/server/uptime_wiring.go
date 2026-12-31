package server

import (
	"context"
	"log"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
	uptimerepositories "github.com/sutantodadang/luncur/internal/uptime/repositories"
	uptimerouters "github.com/sutantodadang/luncur/internal/uptime/routers"
	uptimeservices "github.com/sutantodadang/luncur/internal/uptime/services"
)

// Test seams.
var uptimeInterval = time.Minute

type uptimeResult = uptimeservices.ProbeResult
type uptimeView = uptimeservices.View

func (s *server) newUptimeService(st *store.Store) uptimeservices.Service {
	return uptimeservices.NewService(uptimeservices.Dependencies{
		Repository: uptimerepositories.NewStoreUptimeRepository(st),
		Probe: func(ctx context.Context, url string) uptimeResult {
			if s.uptimeProbeFn != nil {
				return s.uptimeProbeFn(url)
			}
			return uptimeservices.DefaultProbe(ctx, url)
		},
		PublicURL: func(p uptimerepositories.Project, env uptimerepositories.Environment, a uptimerepositories.App) string {
			return s.appURLForEnv(store.App{ID: a.ID, Name: a.Name}, env.Name, p.DefaultEnv)
		},
		Notify: func(ev uptimeservices.NotifyEvent) {
			s.notify(notifyEvent{Event: ev.Event, Project: ev.Project, App: ev.App, Err: ev.Err, Message: ev.Message, URL: ev.URL})
		},
	})
}

func (s *server) uptimeRound(ctx context.Context) {
	s.uptime.Round(ctx)
}

func (s *server) setUptime(a store.App, enabled, external *bool, path *string) error {
	return s.uptime.Set(context.Background(), uptimerepositories.App{
		ID: a.ID, Name: a.Name, Kind: a.Kind, HealthPath: a.HealthPath, Internal: a.Internal, EnvironmentID: a.EnvironmentID,
	}, enabled, external, path)
}

func (s *server) appUptimeView(p store.Project, env store.Environment, a store.App, days int) (uptimeView, error) {
	return s.uptime.View(context.Background(),
		uptimerepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv},
		uptimerepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace},
		uptimerepositories.App{ID: a.ID, Name: a.Name, Kind: a.Kind, HealthPath: a.HealthPath, Internal: a.Internal, EnvironmentID: a.EnvironmentID},
		days)
}

func uptimeProject(p store.Project) uptimerepositories.Project {
	return uptimerepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}
}

func uptimeApp(a store.App) uptimerepositories.App {
	return uptimerepositories.App{
		ID: a.ID, Name: a.Name, Kind: a.Kind, HealthPath: a.HealthPath, Internal: a.Internal, EnvironmentID: a.EnvironmentID,
	}
}

func uptimeResolved(p store.Project, env store.Environment, a store.App) uptimerouters.ResolvedApp {
	return uptimerouters.ResolvedApp{
		Project:     uptimeProject(p),
		Environment: uptimerepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace},
		App:         uptimeApp(a),
	}
}

func (s *server) uptimeEnabled(a store.App, c store.UptimeCheck) bool {
	if !c.Stored {
		return !a.Internal
	}
	return c.Enabled
}

func (s *server) openIncident(p store.Project, title, app, body string) (uptimerepositories.Incident, error) {
	return s.uptime.OpenIncident(context.Background(), uptimeProject(p), title, app, body)
}

func (s *server) StartUptime(ctx context.Context) {
	tick := time.NewTicker(uptimeInterval)
	defer tick.Stop()
	lastRollup := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.uptimeRound(ctx)
		if time.Since(lastRollup) >= time.Hour {
			if err := s.uptime.Rollup(ctx, time.Now()); err != nil {
				log.Printf("uptime roll-up: %v", err)
			}
			lastRollup = time.Now()
		}
	}
}
