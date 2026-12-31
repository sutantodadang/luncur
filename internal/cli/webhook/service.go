// Package webhook implements the `luncur webhook` app auto-deploy domain:
// enable/rotate, show, and disable through the API client.
package webhook

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	WebhookEnable(project, app string) (client.WebhookInfo, error)
	WebhookShow(project, app string) (client.WebhookInfo, error)
	WebhookDisable(project, app string) error
}

// Service is the domain seam the commands talk to.
type Service interface {
	Enable(project, app string) (client.WebhookInfo, string, error)
	Show(project, app string) (client.WebhookInfo, string, error)
	Disable(project, app string) error
}

type service struct {
	client func() (Client, error)
	server func() (string, error)
}

// NewService builds the webhook service from a client factory and a server
// base-URL loader. Enable and Show load the server URL before asking for a
// client, matching the original CLI error ordering.
func NewService(client func() (Client, error), server func() (string, error)) Service {
	return &service{client: client, server: server}
}

// Enable turns on (or rotates) an app's deploy webhook and returns its info
// plus the configured server base URL.
func (s *service) Enable(project, app string) (client.WebhookInfo, string, error) {
	server, err := s.server()
	if err != nil {
		return client.WebhookInfo{}, "", err
	}
	c, err := s.client()
	if err != nil {
		return client.WebhookInfo{}, "", err
	}
	w, err := c.WebhookEnable(project, app)
	return w, server, err
}

// Show reports whether an app's webhook is enabled and its path.
func (s *service) Show(project, app string) (client.WebhookInfo, string, error) {
	server, err := s.server()
	if err != nil {
		return client.WebhookInfo{}, "", err
	}
	c, err := s.client()
	if err != nil {
		return client.WebhookInfo{}, "", err
	}
	w, err := c.WebhookShow(project, app)
	return w, server, err
}

// Disable turns off an app's deploy webhook.
func (s *service) Disable(project, app string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.WebhookDisable(project, app)
}
