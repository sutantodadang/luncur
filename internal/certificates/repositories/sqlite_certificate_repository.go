package repositories

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const domainCols = `id, app_id, hostname, cert_status, cert_error, cert_expires_at, cert_failures, cert_retry_at`

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

func (r *SQLiteRepository) AddDomain(_ context.Context, appID int64, hostname string) (Domain, error) {
	res, err := r.db.Exec(
		`INSERT INTO domains (app_id, hostname, cert_status) VALUES (?, ?, 'none')`, appID, hostname)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Domain{}, ErrDuplicate
		}
		return Domain{}, err
	}
	id, _ := res.LastInsertId()
	return Domain{ID: id, AppID: appID, Hostname: hostname, CertificateState: CertificateState{CertStatus: "none"}}, nil
}

func (r *SQLiteRepository) scanDomains(query string, args ...any) ([]Domain, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Domain
	for rows.Next() {
		var d Domain
		if err := rows.Scan(&d.ID, &d.AppID, &d.Hostname, &d.CertStatus, &d.CertError, &d.CertExpiresAt, &d.CertFailures, &d.CertRetryAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *SQLiteRepository) ListDomains(_ context.Context, appID int64) ([]Domain, error) {
	return r.scanDomains(`SELECT `+domainCols+` FROM domains WHERE app_id = ? ORDER BY id`, appID)
}

func (r *SQLiteRepository) AllDomains(_ context.Context) ([]Domain, error) {
	return r.scanDomains(`SELECT ` + domainCols + ` FROM domains ORDER BY id`)
}

func (r *SQLiteRepository) DeleteDomain(_ context.Context, appID int64, hostname string) error {
	res, err := r.db.Exec(`DELETE FROM domains WHERE app_id = ? AND hostname = ?`, appID, hostname)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) SetDomainCert(_ context.Context, id int64, status, certErr, expiresAt string) error {
	_, err := r.db.Exec(
		`UPDATE domains SET cert_status = ?, cert_error = ?, cert_expires_at = ?, cert_failures = 0, cert_retry_at = 0 WHERE id = ?`,
		status, certErr, expiresAt, id)
	return err
}

// SaveDomainCertificate rejects a result for a domain removed or reassigned during issuance.
func (r *SQLiteRepository) SaveDomainCertificate(_ context.Context, d Domain, c CertificateState) error {
	res, err := r.db.Exec(`UPDATE domains SET cert_status=?,cert_error=?,cert_expires_at=?,cert_failures=?,cert_retry_at=?
 WHERE id=? AND app_id=? AND hostname=?`, c.CertStatus, c.CertError, c.CertExpiresAt, c.CertFailures, c.CertRetryAt, d.ID, d.AppID, d.Hostname)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PanelCertificate reads the hostname and its certificate state in one snapshot.
func (r *SQLiteRepository) PanelCertificate(_ context.Context) (string, CertificateState, error) {
	var host string
	var c CertificateState
	err := r.db.QueryRow(`SELECT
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
func (r *SQLiteRepository) SetPanelDomain(ctx context.Context, host, status string) error {
	return r.writePanelCertificate(ctx, host, CertificateState{CertStatus: status}, true)
}

func (r *SQLiteRepository) SavePanelCertificate(ctx context.Context, host string, c CertificateState) error {
	return r.writePanelCertificate(ctx, host, c, false)
}

func (r *SQLiteRepository) writePanelCertificate(_ context.Context, host string, c CertificateState, changeHost bool) error {
	tx, err := r.db.Begin()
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
