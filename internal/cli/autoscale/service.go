// Package autoscale implements the `luncur autoscale` domain: show, set, and
// disable an app's HorizontalPodAutoscaler through the API client.
package autoscale

import (
	"fmt"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	GetApp(project, app string) (client.AppInfo, error)
	Autoscale(project, app string, min, max, cpu int) error
}

// Outcome describes what Apply did so the command can render the right line.
type Outcome struct {
	// Action is one of "off", "show-off", "show", or "set".
	Action string
	Min    int
	Max    int
	CPU    int
}

// Service is the domain seam the command talks to.
type Service interface {
	Apply(project, app string, min, max, cpu int, minSet, maxSet, cpuSet, off bool) (Outcome, error)
}

type service struct {
	client func() (Client, error)
}

// NewService builds the autoscale service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// Apply preserves the original command ordering: authenticate before checking
// flags or talking to the API.
func (s *service) Apply(project, app string, min, max, cpu int, minSet, maxSet, cpuSet, off bool) (Outcome, error) {
	c, err := s.client()
	if err != nil {
		return Outcome{}, err
	}
	if off {
		if err := c.Autoscale(project, app, 0, 0, 0); err != nil {
			return Outcome{}, err
		}
		return Outcome{Action: "off"}, nil
	}
	if !minSet && !maxSet && !cpuSet {
		a, err := c.GetApp(project, app)
		if err != nil {
			return Outcome{}, err
		}
		if a.Autoscale == nil {
			return Outcome{Action: "show-off"}, nil
		}
		return Outcome{Action: "show", Min: a.Autoscale.Min, Max: a.Autoscale.Max, CPU: a.Autoscale.CPU}, nil
	}
	if !minSet || !maxSet || !cpuSet {
		return Outcome{}, fmt.Errorf("--min, --max, and --cpu are required together (or use --off)")
	}
	if err := c.Autoscale(project, app, min, max, cpu); err != nil {
		return Outcome{}, err
	}
	return Outcome{Action: "set", Min: min, Max: max, CPU: cpu}, nil
}
