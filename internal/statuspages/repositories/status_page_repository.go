// Package repositories defines public status page read/query contracts.
package repositories

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("status page not found")
	ErrSlugTaken = errors.New("status page slug is already in use")
)

type StatusPage struct {
	ProjectID int64
	Slug      string
	Title     string
	Apps      []string
	Enabled   bool
}

type Project struct {
	ID         int64
	Name       string
	DefaultEnv string
}

type Environment struct {
	ID   int64
	Name string
}

type App struct {
	ID   int64
	Name string
	Kind string
}

type UptimeCheck struct {
	State      string
	FailStreak int
}

type UptimeStats struct {
	Pct90d float64
}

type UptimeDay struct {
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
	Title      string
	Status     string
	App        string
	OpenedAt   string
	ResolvedAt string
	Updates    []IncidentUpdate
}

type Repository interface {
	GetStatusPage(ctx context.Context, projectID int64) (StatusPage, error)
	GetStatusPageBySlug(ctx context.Context, slug string) (StatusPage, error)
	SetStatusPage(ctx context.Context, sp StatusPage) error
	DeleteStatusPage(ctx context.Context, projectID int64) error
	Project(ctx context.Context, projectID int64) (Project, error)
	Environment(ctx context.Context, projectID int64, defaultEnv string) (Environment, error)
	AppInEnv(ctx context.Context, envID int64, name string) (App, error)
	UptimeCheck(ctx context.Context, appID int64) (UptimeCheck, error)
	UptimeStats(ctx context.Context, appID int64, now time.Time) (UptimeStats, error)
	UptimeDays(ctx context.Context, appID int64, days int, now time.Time) ([]UptimeDay, error)
	ListIncidents(ctx context.Context, projectID int64, limit int) ([]Incident, error)
}
