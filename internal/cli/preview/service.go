// Package preview implements the `luncur preview` environment domain: list,
// manually create, and remove a project's preview environments through the
// API client.
package preview

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	ListPreviews(project string) ([]client.PreviewInfo, error)
	CreatePreview(project, branch, from string) (client.PreviewInfo, error)
	DeletePreview(project, name string) error
}

// Service is the preview seam the commands talk to.
type Service interface {
	List(project string) ([]client.PreviewInfo, error)
	Create(project, branch, from string) (client.PreviewInfo, error)
	Remove(project, name string) error
}

type service struct {
	client func() (Client, error)
}

// NewService builds the preview service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// List returns a project's preview environments.
func (s *service) List(project string) ([]client.PreviewInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListPreviews(project)
}

// Create manually creates (or re-resolves) a preview environment for a branch.
func (s *service) Create(project, branch, from string) (client.PreviewInfo, error) {
	c, err := s.client()
	if err != nil {
		return client.PreviewInfo{}, err
	}
	return c.CreatePreview(project, branch, from)
}

// Remove deletes a preview environment by name.
func (s *service) Remove(project, name string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.DeletePreview(project, name)
}
