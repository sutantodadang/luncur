// Package audit implements the `luncur audit` domain: list the audit log of
// successful mutating requests through the API client.
package audit

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	AuditList(limit, offset int, user, contains string) ([]client.AuditEntry, error)
}

// Service is the audit seam the command talks to.
type Service interface {
	List(limit, offset int, user, contains string) ([]client.AuditEntry, error)
}

type service struct {
	client func() (Client, error)
}

// NewService builds the audit service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// List returns audit entries matching the given filters.
func (s *service) List(limit, offset int, user, contains string) ([]client.AuditEntry, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.AuditList(limit, offset, user, contains)
}
