package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
)

type StoreUptimeRepository struct {
	store *store.Store
}

func NewStoreUptimeRepository(st *store.Store) *StoreUptimeRepository {
	return &StoreUptimeRepository{store: st}
}

func mapErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func mapCheck(c store.UptimeCheck) Check {
	return Check{AppID: c.AppID, Enabled: c.Enabled, External: c.External, Path: c.Path,
		State: c.State, FailStreak: c.FailStreak, OKStreak: c.OKStreak, LastAt: c.LastAt, LastError: c.LastError, Stored: c.Stored}
}

func mapIncident(in store.Incident) Incident {
	out := Incident{ID: in.ID, ProjectID: in.ProjectID, AppID: in.AppID, App: in.App, Title: in.Title,
		Status: in.Status, Auto: in.Auto, OpenedAt: in.OpenedAt, ResolvedAt: in.ResolvedAt}
	for _, u := range in.Updates {
		out.Updates = append(out.Updates, IncidentUpdate{Body: u.Body, CreatedAt: u.CreatedAt})
	}
	return out
}

func (r *StoreUptimeRepository) ListProjects(context.Context) ([]Project, error) {
	list, err := r.store.ListProjects()
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Project, len(list))
	for i, p := range list {
		out[i] = Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}
	}
	return out, nil
}

func (r *StoreUptimeRepository) ListApps(_ context.Context, projectID int64) ([]App, error) {
	list, err := r.store.ListApps(projectID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]App, len(list))
	for i, a := range list {
		out[i] = App{ID: a.ID, Name: a.Name, Kind: a.Kind, HealthPath: a.HealthPath, Internal: a.Internal, EnvironmentID: a.EnvironmentID}
	}
	return out, nil
}

func (r *StoreUptimeRepository) GetApp(_ context.Context, projectID int64, name string) (App, error) {
	a, err := r.store.GetApp(projectID, name)
	if err != nil {
		return App{}, mapErr(err)
	}
	return App{ID: a.ID, Name: a.Name, Kind: a.Kind, HealthPath: a.HealthPath, Internal: a.Internal, EnvironmentID: a.EnvironmentID}, nil
}

func (r *StoreUptimeRepository) GetEnvironment(_ context.Context, id int64) (Environment, error) {
	env, err := r.store.GetEnvironmentByID(id)
	if err != nil {
		return Environment{}, mapErr(err)
	}
	return Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace}, nil
}

func (r *StoreUptimeRepository) GetCheck(_ context.Context, appID int64) (Check, error) {
	c, err := r.store.GetUptimeCheck(appID)
	if err != nil {
		return Check{}, mapErr(err)
	}
	return mapCheck(c), nil
}

func (r *StoreUptimeRepository) LatestDeploymentStatus(_ context.Context, appID int64) (string, error) {
	d, err := r.store.LatestDeployment(appID)
	if err != nil {
		return "", mapErr(err)
	}
	return d.Status, nil
}

func (r *StoreUptimeRepository) AddSample(_ context.Context, appID int64, smp Sample) error {
	return r.store.AddUptimeSample(appID, store.UptimeSample{At: smp.At, OK: smp.OK, LatencyMS: smp.LatencyMS, Code: smp.Code})
}

func (r *StoreUptimeRepository) SetCheckState(_ context.Context, c Check) error {
	return r.store.SetUptimeState(store.UptimeCheck{AppID: c.AppID, Enabled: c.Enabled, External: c.External, Path: c.Path,
		State: c.State, FailStreak: c.FailStreak, OKStreak: c.OKStreak, LastAt: c.LastAt, LastError: c.LastError, Stored: c.Stored})
}

func (r *StoreUptimeRepository) SetCheckConfig(_ context.Context, appID int64, enabled, external bool, path string) error {
	return r.store.SetUptimeConfig(appID, enabled, external, path)
}

func (r *StoreUptimeRepository) GetStats(_ context.Context, appID int64, now time.Time) (Stats, error) {
	st, err := r.store.GetUptimeStats(appID, now)
	if err != nil {
		return Stats{}, err
	}
	return Stats{Pct24h: st.Pct24h, Pct30d: st.Pct30d, Pct90d: st.Pct90d, P95MS: st.P95MS, Recent: st.Recent}, nil
}

func (r *StoreUptimeRepository) Days(_ context.Context, appID int64, days int, now time.Time) ([]Day, error) {
	list, err := r.store.UptimeDays(appID, days, now)
	if err != nil {
		return nil, err
	}
	out := make([]Day, len(list))
	for i, d := range list {
		out[i] = Day{Day: d.Day, OK: d.OK, Total: d.Total, Pct: d.Pct, P95MS: d.P95MS, NoData: d.NoData, Outage: d.Outage, Partial: d.Partial}
	}
	return out, nil
}

func (r *StoreUptimeRepository) RollupP95(_ context.Context, now time.Time) error {
	return r.store.RollupUptimeP95(now)
}

func (r *StoreUptimeRepository) OpenIncident(_ context.Context, projectID, appID int64, title string, auto bool) (Incident, error) {
	in, err := r.store.OpenIncident(projectID, appID, title, auto)
	if err != nil {
		return Incident{}, mapErr(err)
	}
	return mapIncident(in), nil
}

func (r *StoreUptimeRepository) GetIncident(_ context.Context, id int64) (Incident, error) {
	in, err := r.store.GetIncident(id)
	if err != nil {
		return Incident{}, mapErr(err)
	}
	return mapIncident(in), nil
}

func (r *StoreUptimeRepository) ListIncidents(_ context.Context, projectID int64, limit int) ([]Incident, error) {
	list, err := r.store.ListIncidents(projectID, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Incident, len(list))
	for i, in := range list {
		out[i] = mapIncident(in)
	}
	return out, nil
}

func (r *StoreUptimeRepository) OpenAutoIncident(_ context.Context, appID int64) (Incident, error) {
	in, err := r.store.OpenAutoIncident(appID)
	if err != nil {
		return Incident{}, mapErr(err)
	}
	return mapIncident(in), nil
}

func (r *StoreUptimeRepository) AddIncidentUpdate(_ context.Context, id int64, body string) error {
	return r.store.AddIncidentUpdate(id, body)
}

func (r *StoreUptimeRepository) ResolveIncident(_ context.Context, id int64) error {
	return r.store.ResolveIncident(id)
}
