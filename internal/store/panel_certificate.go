package store

import "context"

// PanelCertificate reads the hostname and its certificate state in one snapshot.
func (s *Store) PanelCertificate() (string, CertificateState, error) {
	host, c, err := s.certificateService().PanelCertificate(context.Background())
	return host, c, mapCertificateError(err)
}

// SetPanelDomain resets the retry schedule and prevents the previous host's
// certificate from being attached to a different domain.
func (s *Store) SetPanelDomain(host, status string) error {
	return mapCertificateError(s.certificateService().SetPanelDomain(context.Background(), host, status))
}

func (s *Store) SavePanelCertificate(host string, c CertificateState) error {
	return mapCertificateError(s.certificateService().SavePanelCertificate(context.Background(), host, c))
}
