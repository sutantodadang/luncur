// Package sweep implements the `luncur sweep` hyperparameter-sweep domain:
// start, ls, status, and stop over a kind=job app through the API client.
package sweep

import (
	"fmt"
	"os"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	StartSweep(project, app, paramsYAML, metric, direction string, maxTrials, parallel int, earlyStop bool, nodes int, framework string) (client.SweepInfo, error)
	ListSweeps(project, app string) ([]client.SweepInfo, error)
	GetSweep(project, app, id string) (client.SweepInfo, error)
	StopSweep(project, app, id string) (client.SweepInfo, error)
}

// Service is the domain seam the commands talk to.
type Service interface {
	Start(project, app, paramsPath, metric, direction string, maxTrials, parallel int, earlyStop bool, nodes int, framework string) (client.SweepInfo, error)
	List(project, app string) ([]client.SweepInfo, error)
	Status(project, app, id string) (client.SweepInfo, error)
	Stop(project, app, id string) (client.SweepInfo, error)
}

type service struct {
	client func() (Client, error)
}

// NewService builds the sweep service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// Start reads the params.yaml from disk, then asks for a client and starts
// the sweep, matching the original CLI error ordering.
func (s *service) Start(project, app, paramsPath, metric, direction string, maxTrials, parallel int, earlyStop bool, nodes int, framework string) (client.SweepInfo, error) {
	b, err := os.ReadFile(paramsPath)
	if err != nil {
		return client.SweepInfo{}, fmt.Errorf("read %s: %w", paramsPath, err)
	}
	c, err := s.client()
	if err != nil {
		return client.SweepInfo{}, err
	}
	return c.StartSweep(project, app, string(b), metric, direction, maxTrials, parallel, earlyStop, nodes, framework)
}

// List returns a job app's sweeps.
func (s *service) List(project, app string) ([]client.SweepInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListSweeps(project, app)
}

// Status returns one sweep with its trial list.
func (s *service) Status(project, app, id string) (client.SweepInfo, error) {
	c, err := s.client()
	if err != nil {
		return client.SweepInfo{}, err
	}
	return c.GetSweep(project, app, id)
}

// Stop stops a running sweep (idempotent).
func (s *service) Stop(project, app, id string) (client.SweepInfo, error) {
	c, err := s.client()
	if err != nil {
		return client.SweepInfo{}, err
	}
	return c.StopSweep(project, app, id)
}
