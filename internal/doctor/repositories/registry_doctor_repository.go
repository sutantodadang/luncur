package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/registry"
)

// RegistryDoctorRepository queries the in-cluster registry catalog.
type RegistryDoctorRepository struct {
	host string
}

func NewRegistryDoctorRepository(host string) *RegistryDoctorRepository {
	return &RegistryDoctorRepository{host: host}
}

func (r *RegistryDoctorRepository) Repositories(ctx context.Context) ([]string, error) {
	client := &registry.Client{Host: r.host}
	return client.Repositories(ctx)
}
