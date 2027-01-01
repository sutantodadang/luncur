package store

import (
	"context"
	"errors"

	certificaterepositories "github.com/sutantodadang/luncur/internal/certificates/repositories"
	certificateservices "github.com/sutantodadang/luncur/internal/certificates/services"
)

// Domain is a custom hostname attached to an app, with TLS cert state.
type Domain = certificaterepositories.Domain

// CertificateState keeps the active leaf expiry separate from the latest attempt.
type CertificateState = certificaterepositories.CertificateState

func (s *Store) certificateService() *certificateservices.Service {
	return certificateservices.NewService(certificaterepositories.NewSQLiteRepository(s.db))
}

func mapCertificateError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, certificaterepositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *Store) AddDomain(appID int64, hostname string) (Domain, error) {
	d, err := s.certificateService().AddDomain(context.Background(), appID, hostname)
	return d, mapCertificateError(err)
}

func (s *Store) ListDomains(appID int64) ([]Domain, error) {
	list, err := s.certificateService().ListDomains(context.Background(), appID)
	return list, mapCertificateError(err)
}

func (s *Store) AllDomains() ([]Domain, error) {
	list, err := s.certificateService().AllDomains(context.Background())
	return list, mapCertificateError(err)
}

func (s *Store) DeleteDomain(appID int64, hostname string) error {
	return mapCertificateError(s.certificateService().DeleteDomain(context.Background(), appID, hostname))
}

func (s *Store) SetDomainCert(id int64, status, certErr, expiresAt string) error {
	return mapCertificateError(s.certificateService().SetDomainCert(context.Background(), id, status, certErr, expiresAt))
}

// SaveDomainCertificate rejects a result for a domain removed or reassigned during issuance.
func (s *Store) SaveDomainCertificate(d Domain, c CertificateState) error {
	return mapCertificateError(s.certificateService().SaveDomainCertificate(context.Background(), d, c))
}
