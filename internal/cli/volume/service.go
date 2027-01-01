// Package volume implements the `luncur volume` persistent-volume domain:
// add, list, and remove through the API client.
package volume

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	AddVolume(project, app, name, path string, sizeGB int) (client.VolumeInfo, error)
	ListVolumes(project, app string) ([]client.VolumeInfo, error)
	RemoveVolume(project, app, name string, purge bool) error
}

// Service is the volume seam the commands talk to.
type Service interface {
	Add(project, app, name, path string, sizeGB int) (client.VolumeInfo, error)
	List(project, app string) ([]client.VolumeInfo, error)
	Remove(project, app, name string, purge bool) error
}

type service struct {
	client func() (Client, error)
}

// NewService builds the volume service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// Add attaches a persistent volume to an app.
func (s *service) Add(project, app, name, path string, sizeGB int) (client.VolumeInfo, error) {
	c, err := s.client()
	if err != nil {
		return client.VolumeInfo{}, err
	}
	return c.AddVolume(project, app, name, path, sizeGB)
}

// List returns an app's persistent volumes.
func (s *service) List(project, app string) ([]client.VolumeInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListVolumes(project, app)
}

// Remove detaches a volume, optionally purging its cluster PVC and data.
func (s *service) Remove(project, app, name string, purge bool) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.RemoveVolume(project, app, name, purge)
}
