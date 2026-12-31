// Package repositories defines uptime probe and incident persistence contracts.
package repositories

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("not found")

type Project struct {
	ID         int64
	Name       string
	DefaultEnv string
}

type Environment struct {
	ID        int64
	Name      string
	Namespace string
}

type App struct {
	ID            int64
	Name          string
	Kind          string
	HealthPath    string
	Internal      bool
	EnvironmentID int64
}

type Check struct {
	AppID      int64  `json:"-"`
	Enabled    bool   `json:"enabled"`
	External   bool   `json:"external"`
	Path       string `json:"path"`
	State      string `json:"state"`
	FailStreak int    `json:"fail_streak"`
	OKStreak   int    `json:"ok_streak"`
	LastAt     string `json:"last_at"`
	LastError  string `json:"last_error"`
	Stored     bool   `json:"-"`
}

type Sample struct {
	At        time.Time
	OK        bool
	LatencyMS int
	Code      int
}

type Stats struct {
	Pct24h float64 `json:"pct_24h"`
	Pct30d float64 `json:"pct_30d"`
	Pct90d float64 `json:"pct_90d"`
	P95MS  int     `json:"p95_ms_24h"`
	Recent []int   `json:"recent"`
}

type Day struct {
	Day     string  `json:"day"`
	OK      int     `json:"ok"`
	Total   int     `json:"total"`
	Pct     float64 `json:"pct"`
	P95MS   int     `json:"p95_ms"`
	NoData  bool    `json:"no_data"`
	Outage  bool    `json:"outage"`
	Partial bool    `json:"partial"`
}

type IncidentUpdate struct {
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type Incident struct {
	ID         int64            `json:"id"`
	ProjectID  int64            `json:"-"`
	AppID      int64            `json:"-"`
	App        string           `json:"app,omitempty"`
	Title      string           `json:"title"`
	Status     string           `json:"status"`
	Auto       bool             `json:"auto"`
	OpenedAt   string           `json:"opened_at"`
	ResolvedAt string           `json:"resolved_at,omitempty"`
	Updates    []IncidentUpdate `json:"updates,omitempty"`
}

type Repository interface {
	ListProjects(ctx context.Context) ([]Project, error)
	ListApps(ctx context.Context, projectID int64) ([]App, error)
	GetApp(ctx context.Context, projectID int64, name string) (App, error)
	GetEnvironment(ctx context.Context, id int64) (Environment, error)
	GetCheck(ctx context.Context, appID int64) (Check, error)
	LatestDeploymentStatus(ctx context.Context, appID int64) (string, error)
	AddSample(ctx context.Context, appID int64, smp Sample) error
	SetCheckState(ctx context.Context, c Check) error
	SetCheckConfig(ctx context.Context, appID int64, enabled, external bool, path string) error
	GetStats(ctx context.Context, appID int64, now time.Time) (Stats, error)
	Days(ctx context.Context, appID int64, days int, now time.Time) ([]Day, error)
	RollupP95(ctx context.Context, now time.Time) error
	OpenIncident(ctx context.Context, projectID, appID int64, title string, auto bool) (Incident, error)
	GetIncident(ctx context.Context, id int64) (Incident, error)
	ListIncidents(ctx context.Context, projectID int64, limit int) ([]Incident, error)
	OpenAutoIncident(ctx context.Context, appID int64) (Incident, error)
	AddIncidentUpdate(ctx context.Context, id int64, body string) error
	ResolveIncident(ctx context.Context, id int64) error
}
