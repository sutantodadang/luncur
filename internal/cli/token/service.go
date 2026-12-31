// Package token implements the `luncur token` domain: list and revoke personal
// API tokens through the API client.
package token

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	ListTokens() ([]client.TokenInfo, error)
	RevokeToken(id int64) error
}

// Service is the token seam the commands talk to.
type Service interface {
	List() ([]client.TokenInfo, error)
	Revoke(id int64) error
}

type service struct {
	client func() (Client, error)
}

// NewService builds the token service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// List returns the caller's API tokens.
func (s *service) List() ([]client.TokenInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListTokens()
}

// Revoke revokes the token with the given id.
func (s *service) Revoke(id int64) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.RevokeToken(id)
}
