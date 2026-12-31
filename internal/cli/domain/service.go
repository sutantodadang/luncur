// Package domain implements the `luncur domain` custom-domain domain: add,
// list, remove, and retry certificates through the API client.
package domain

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	SetEnv(string) *client.Client
	AddDomain(project, app, hostname string) (client.DomainInfo, error)
	ListDomains(project, app string) ([]client.DomainInfo, error)
	DeleteDomain(project, app, hostname string) error
	RetryDomain(project, app, hostname string) error
}

// Service is the domain seam the commands talk to.
type Service interface {
	Add(project, env, app, hostname string) (client.DomainInfo, error)
	List(project, env, app string) ([]client.DomainInfo, error)
	Remove(project, env, app, hostname string) error
	Retry(project, env, app, hostname string) error
}

type service struct {
	client func() (Client, error)
}

// NewService builds the custom-domain service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// Add attaches a custom domain to an app.
func (s *service) Add(project, env, app, hostname string) (client.DomainInfo, error) {
	c, err := s.client()
	if err != nil {
		return client.DomainInfo{}, err
	}
	c.SetEnv(env)
	return c.AddDomain(project, app, hostname)
}

// List returns an app's custom domains.
func (s *service) List(project, env, app string) ([]client.DomainInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	c.SetEnv(env)
	return c.ListDomains(project, app)
}

// Remove detaches a custom domain from an app.
func (s *service) Remove(project, env, app, hostname string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	c.SetEnv(env)
	return c.DeleteDomain(project, app, hostname)
}

// Retry retries certificate issuance for a domain.
func (s *service) Retry(project, env, app, hostname string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	c.SetEnv(env)
	return c.RetryDomain(project, app, hostname)
}
