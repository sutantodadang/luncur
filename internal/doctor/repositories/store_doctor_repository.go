package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/store"
)

// StoreDoctorRepository adapts the existing SQLite store methods for doctor.
type StoreDoctorRepository struct {
	store *store.Store
}

func NewStoreDoctorRepository(st *store.Store) *StoreDoctorRepository {
	return &StoreDoctorRepository{store: st}
}

func (r *StoreDoctorRepository) Ping(ctx context.Context) error { return r.store.Ping() }

func (r *StoreDoctorRepository) StuckDeployments(ctx context.Context, minutes int) ([]StuckDeployment, error) {
	list, err := r.store.StuckDeployments(minutes)
	if err != nil {
		return nil, err
	}
	out := make([]StuckDeployment, len(list))
	for i, d := range list {
		out[i] = StuckDeployment{ID: d.ID}
	}
	return out, nil
}

func (r *StoreDoctorRepository) Domains(ctx context.Context) ([]Certificate, error) {
	domains, err := r.store.AllDomains()
	if err != nil {
		return nil, err
	}
	out := make([]Certificate, len(domains))
	for i, d := range domains {
		out[i] = Certificate{Host: d.Hostname, Status: d.CertStatus, ExpiresAt: d.CertExpiresAt}
	}
	return out, nil
}

func (r *StoreDoctorRepository) PanelCertificate(ctx context.Context) (string, Certificate, error) {
	host, cert, err := r.store.PanelCertificate()
	if err != nil {
		return "", Certificate{}, err
	}
	return host, Certificate{Host: host, Status: cert.CertStatus, ExpiresAt: cert.CertExpiresAt}, nil
}

func (r *StoreDoctorRepository) Setting(ctx context.Context, key string) (string, error) {
	v, err := r.store.GetSetting(key)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrSettingMissing
	}
	return v, err
}
