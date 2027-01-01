// Package backup implements the `luncur backup` domain: create, list, prune
// state backups and verify a local archive.
package backup

import "github.com/sutantodadang/luncur/internal/client"

// Client is the subset of *client.Client the domain needs.
type Client interface {
	CreateBackup(noUpload bool) (client.BackupInfo, error)
	ListBackups() ([]client.BackupInfo, error)
	PruneBackups() (int, error)
}

// Report is the result of a scratch restore verification.
type Report struct {
	Files     []string
	Tables    int
	Integrity string
	SealerKey bool
}

// Service is the backup seam the commands talk to.
type Service interface {
	Create(noUpload bool) (client.BackupInfo, error)
	List() ([]client.BackupInfo, error)
	Prune() (int, error)
	Verify(archivePath string) (Report, error)
}

type service struct {
	client func() (Client, error)
	verify func(string) (Report, error)
}

// NewService builds the backup service from a client factory and an archive
// verifier.
func NewService(client func() (Client, error), verify func(string) (Report, error)) Service {
	return &service{client: client, verify: verify}
}

func (s *service) Create(noUpload bool) (client.BackupInfo, error) {
	c, err := s.client()
	if err != nil {
		return client.BackupInfo{}, err
	}
	return c.CreateBackup(noUpload)
}

func (s *service) List() ([]client.BackupInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListBackups()
}

func (s *service) Prune() (int, error) {
	c, err := s.client()
	if err != nil {
		return 0, err
	}
	return c.PruneBackups()
}

// Verify is local-only and never needs an API client.
func (s *service) Verify(archivePath string) (Report, error) {
	return s.verify(archivePath)
}
