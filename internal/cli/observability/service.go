// Package observability implements the CLI's app inspection and runtime
// commands: health, status, metrics, and logs, through the API client.
package observability

import (
	"fmt"
	"io"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	SetEnv(string) *client.Client
	SetHealth(project, app, path string) error
	MetricsHistory(project, app string) ([]client.MetricSample, error)
	GetApp(project, app string) (client.AppInfo, error)
	AppMetrics(project, app string) (client.MetricsInfo, error)
	ListApps(project string) ([]client.AppInfo, error)
	DeployLogs(project, app, id string) ([]byte, error)
	FollowDeployLogs(project, app, id string, w io.Writer) error
	RuntimeLogs(project, app string, follow bool, tail int64, since string, w io.Writer) error
}

// Status is either one app's detail (App set) or a project's app list (Apps).
type Status struct {
	App     *client.AppInfo
	Metrics client.MetricsInfo
	Apps    []client.AppInfo
}

// Service is the observability seam the commands talk to.
type Service interface {
	SetHealth(project, app, path string) error
	Metrics(project, app string) ([]client.MetricSample, error)
	Status(project, app string) (Status, error)
	Logs(project, app, env, deploy string, follow bool, tail int64, since string, w io.Writer) error
}

type service struct {
	client func() (Client, error)
}

// NewService builds the observability service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// SetHealth sets or clears an app's HTTP health check path.
func (s *service) SetHealth(project, app, path string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.SetHealth(project, app, path)
}

// Metrics returns an app's sampled CPU/memory history.
func (s *service) Metrics(project, app string) ([]client.MetricSample, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.MetricsHistory(project, app)
}

// Status fetches one app's detail plus metrics, or the project's app list.
func (s *service) Status(project, app string) (Status, error) {
	c, err := s.client()
	if err != nil {
		return Status{}, err
	}
	if app != "" {
		a, err := c.GetApp(project, app)
		if err != nil {
			return Status{}, err
		}
		m, err := c.AppMetrics(project, app)
		if err != nil {
			return Status{}, err
		}
		return Status{App: &a, Metrics: m}, nil
	}
	apps, err := c.ListApps(project)
	if err != nil {
		return Status{}, err
	}
	return Status{Apps: apps}, nil
}

// Logs preserves the original command ordering: authenticate and select the
// environment before validating --tail/--since against --deploy.
func (s *service) Logs(project, app, env, deploy string, follow bool, tail int64, since string, w io.Writer) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	c.SetEnv(env)
	if deploy != "" && (tail > 0 || since != "") {
		return fmt.Errorf("--tail/--since apply to runtime logs only, not --deploy build logs")
	}
	switch {
	case deploy != "" && follow:
		return c.FollowDeployLogs(project, app, deploy, w)
	case deploy != "":
		b, err := c.DeployLogs(project, app, deploy)
		if err != nil {
			return err
		}
		_, _ = w.Write(b)
		return nil
	default:
		return c.RuntimeLogs(project, app, follow, tail, since, w)
	}
}
