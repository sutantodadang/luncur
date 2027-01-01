// Package env implements the `luncur env` app environment-variable domain:
// set, unset, list, and bulk push through the API client.
package env

// Client is the subset of *client.Client the domain needs.
type Client interface {
	EnvSet(project, app, key, value string) error
	EnvUnset(project, app, key string) error
	EnvList(project, app string) (map[string]string, error)
	EnvPush(project, app, dotenv string) (int, error)
}

// Service is the env-var seam the commands talk to.
type Service interface {
	Set(project, app, key, value string) error
	Unset(project, app, key string) error
	List(project, app string) (map[string]string, error)
	Push(project, app, dotenv string) (int, error)
}

type service struct {
	client func() (Client, error)
}

// NewService builds the env service from a client factory.
func NewService(client func() (Client, error)) Service {
	return &service{client: client}
}

// Set assigns an environment variable on an app.
func (s *service) Set(project, app, key, value string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.EnvSet(project, app, key, value)
}

// Unset removes an environment variable from an app.
func (s *service) Unset(project, app, key string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.EnvUnset(project, app, key)
}

// List returns an app's environment variables.
func (s *service) List(project, app string) (map[string]string, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.EnvList(project, app)
}

// Push bulk-sets environment variables from dotenv text.
func (s *service) Push(project, app, dotenv string) (int, error) {
	c, err := s.client()
	if err != nil {
		return 0, err
	}
	return c.EnvPush(project, app, dotenv)
}
