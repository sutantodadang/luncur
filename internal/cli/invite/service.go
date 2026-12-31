// Package invite implements the `luncur invite` registration-invite domain:
// create, list, and revoke through the API client.
package invite

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	CreateInvite(role, email string) (client.InviteInfo, error)
	ListInvites() ([]client.InviteInfo, error)
	RevokeInvite(token string) error
}

// Service is the domain seam the commands talk to.
type Service interface {
	Create(role, email string) (client.InviteInfo, string, error)
	List() ([]client.InviteInfo, error)
	Revoke(token string) error
}

type service struct {
	client func() (Client, error)
	server func() (string, error)
}

// NewService builds the invite service from a client factory and a server
// base-URL loader. Create asks for the client and creates the invite before
// loading the server URL, matching the original CLI error ordering.
func NewService(client func() (Client, error), server func() (string, error)) Service {
	return &service{client: client, server: server}
}

// Create creates a single-use invite and returns it plus the configured
// server base URL for printing the full invite link.
func (s *service) Create(role, email string) (client.InviteInfo, string, error) {
	c, err := s.client()
	if err != nil {
		return client.InviteInfo{}, "", err
	}
	inv, err := c.CreateInvite(role, email)
	if err != nil {
		return client.InviteInfo{}, "", err
	}
	server, err := s.server()
	if err != nil {
		return client.InviteInfo{}, "", err
	}
	return inv, server, nil
}

// List returns all registration invites.
func (s *service) List() ([]client.InviteInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListInvites()
}

// Revoke revokes an invite by token.
func (s *service) Revoke(token string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.RevokeInvite(token)
}
