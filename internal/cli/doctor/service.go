// Package doctor implements the `luncur doctor` one-shot server diagnostics
// domain, appending a client-side version-match check.
package doctor

import (
	"fmt"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	Doctor() (serverVersion string, checks []client.DoctorCheck, err error)
}

// Service is the doctor seam the command talks to.
type Service interface {
	Diagnose() ([]client.DoctorCheck, error)
}

type service struct {
	client     func() (Client, error)
	cliVersion string
}

// NewService builds the doctor service from a client factory and the CLI's
// own build version.
func NewService(client func() (Client, error), cliVersion string) Service {
	return &service{client: client, cliVersion: cliVersion}
}

// Diagnose runs the server diagnostics and appends the version-match row.
func (s *service) Diagnose() ([]client.DoctorCheck, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	serverVersion, checks, err := c.Doctor()
	if err != nil {
		return nil, err
	}
	return append(checks, versionCheck(s.cliVersion, serverVersion)), nil
}

// versionCheck compares the CLI's own build version against the server's
// reported version.
func versionCheck(cliVersion, serverVersion string) client.DoctorCheck {
	if cliVersion == serverVersion {
		return client.DoctorCheck{Name: "version", Status: "ok",
			Detail: fmt.Sprintf("client %s == server %s", cliVersion, serverVersion)}
	}
	return client.DoctorCheck{Name: "version", Status: "warn",
		Detail: fmt.Sprintf("client %s != server %s", cliVersion, serverVersion)}
}
