package store

import (
	"database/sql"
	"errors"
)

// PanelCertificate reads the hostname and its certificate state in one snapshot.
func (s *Store) PanelCertificate() (string, CertificateState, error) {
	var host string
	var c CertificateState
	err := s.db.QueryRow(`SELECT
  COALESCE((SELECT value FROM settings WHERE key='panel_domain'),''),
  COALESCE((SELECT value FROM settings WHERE key='panel_cert_status'),''),
  COALESCE((SELECT value FROM settings WHERE key='panel_cert_error'),''),
  COALESCE((SELECT value FROM settings WHERE key='panel_cert_expires_at'),''),
  COALESCE((SELECT value FROM settings WHERE key='panel_cert_failures'),0),
  COALESCE((SELECT value FROM settings WHERE key='panel_cert_retry_at'),0)`).Scan(&host, &c.CertStatus, &c.CertError, &c.CertExpiresAt, &c.CertFailures, &c.CertRetryAt)
	return host, c, err
}

// SetPanelDomain resets the retry schedule and prevents the previous host's
// certificate from being attached to a different domain.
func (s *Store) SetPanelDomain(host, status string) error {
	return s.writePanelCertificate(host, CertificateState{CertStatus: status}, true)
}

func (s *Store) SavePanelCertificate(host string, c CertificateState) error {
	return s.writePanelCertificate(host, c, false)
}

func (s *Store) writePanelCertificate(host string, c CertificateState, changeHost bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	var current string
	err = tx.QueryRow("SELECT value FROM settings WHERE key='panel_domain'").Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !changeHost && (err != nil || current != host) {
		return ErrNotFound
	}
	if changeHost && current == host && c.CertStatus == "none" {
		err = tx.QueryRow("SELECT value FROM settings WHERE key='panel_cert_expires_at'").Scan(&c.CertExpiresAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO settings(key,value) VALUES
 ('panel_domain',?),('panel_cert_status',?),('panel_cert_error',?),('panel_cert_expires_at',?),
 ('panel_cert_failures',?),('panel_cert_retry_at',?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, host, c.CertStatus, c.CertError, c.CertExpiresAt, c.CertFailures, c.CertRetryAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}
