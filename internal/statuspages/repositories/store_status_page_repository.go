package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
)

// StoreStatusPageRepository adapts the existing SQLite store for public status pages.
type StoreStatusPageRepository struct {
	store *store.Store
}

func NewStoreStatusPageRepository(st *store.Store) *StoreStatusPageRepository {
	return &StoreStatusPageRepository{store: st}
}

func mapErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if errors.Is(err, store.ErrSlugTaken) {
		return ErrSlugTaken
	}
	return err
}

func (r *StoreStatusPageRepository) GetStatusPage(ctx context.Context, projectID int64) (StatusPage, error) {
	sp, err := r.store.GetStatusPage(projectID)
	if err != nil {
		return StatusPage{}, mapErr(err)
	}
	return StatusPage{ProjectID: sp.ProjectID, Slug: sp.Slug, Title: sp.Title, Apps: sp.Apps, Enabled: sp.Enabled}, nil
}

func (r *StoreStatusPageRepository) GetStatusPageBySlug(ctx context.Context, slug string) (StatusPage, error) {
	sp, err := r.store.GetStatusPageBySlug(slug)
	if err != nil {
		return StatusPage{}, mapErr(err)
	}
	return StatusPage{ProjectID: sp.ProjectID, Slug: sp.Slug, Title: sp.Title, Apps: sp.Apps, Enabled: sp.Enabled}, nil
}

func (r *StoreStatusPageRepository) SetStatusPage(ctx context.Context, sp StatusPage) error {
	return mapErr(r.store.SetStatusPage(store.StatusPage{
		ProjectID: sp.ProjectID, Slug: sp.Slug, Title: sp.Title, Apps: sp.Apps, Enabled: sp.Enabled,
	}))
}

func (r *StoreStatusPageRepository) DeleteStatusPage(ctx context.Context, projectID int64) error {
	return r.store.DeleteStatusPage(projectID)
}

func (r *StoreStatusPageRepository) Project(ctx context.Context, projectID int64) (Project, error) {
	p, err := r.store.GetProjectByID(projectID)
	if err != nil {
		return Project{}, mapErr(err)
	}
	return Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}, nil
}

func (r *StoreStatusPageRepository) Environment(ctx context.Context, projectID int64, defaultEnv string) (Environment, error) {
	env, err := r.store.GetEnvironment(projectID, defaultEnv)
	if err != nil {
		return Environment{}, mapErr(err)
	}
	return Environment{ID: env.ID, Name: env.Name}, nil
}

func (r *StoreStatusPageRepository) AppInEnv(ctx context.Context, envID int64, name string) (App, error) {
	a, err := r.store.GetAppInEnv(envID, name)
	if err != nil {
		return App{}, mapErr(err)
	}
	return App{ID: a.ID, Name: a.Name, Kind: a.Kind}, nil
}

func (r *StoreStatusPageRepository) UptimeCheck(ctx context.Context, appID int64) (UptimeCheck, error) {
	c, err := r.store.GetUptimeCheck(appID)
	if err != nil {
		return UptimeCheck{}, err
	}
	return UptimeCheck{State: c.State, FailStreak: c.FailStreak}, nil
}

func (r *StoreStatusPageRepository) UptimeStats(ctx context.Context, appID int64, now time.Time) (UptimeStats, error) {
	st, err := r.store.GetUptimeStats(appID, now)
	if err != nil {
		return UptimeStats{}, err
	}
	return UptimeStats{Pct90d: st.Pct90d}, nil
}

func (r *StoreStatusPageRepository) UptimeDays(ctx context.Context, appID int64, days int, now time.Time) ([]UptimeDay, error) {
	daysList, err := r.store.UptimeDays(appID, days, now)
	if err != nil {
		return nil, err
	}
	out := make([]UptimeDay, len(daysList))
	for i, d := range daysList {
		out[i] = UptimeDay{Day: d.Day, OK: d.OK, Total: d.Total, Pct: d.Pct, P95MS: d.P95MS, NoData: d.NoData, Outage: d.Outage, Partial: d.Partial}
	}
	return out, nil
}

func (r *StoreStatusPageRepository) ListIncidents(ctx context.Context, projectID int64, limit int) ([]Incident, error) {
	list, err := r.store.ListIncidents(projectID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Incident, len(list))
	for i, in := range list {
		updates := make([]IncidentUpdate, len(in.Updates))
		for j, u := range in.Updates {
			updates[j] = IncidentUpdate{Body: u.Body, CreatedAt: u.CreatedAt}
		}
		out[i] = Incident{Title: in.Title, Status: in.Status, App: in.App, OpenedAt: in.OpenedAt, ResolvedAt: in.ResolvedAt, Updates: updates}
	}
	return out, nil
}
