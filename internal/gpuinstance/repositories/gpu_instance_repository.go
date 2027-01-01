// Package repositories defines GPU instance persistence contracts.
package repositories

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("not found")

// GPUInstance tracks one rented GPU cloud VM so luncur can stop billing on
// idle and show provenance in the panel. Provider state (vast.ai's
// actual_status) is fetched live; Status here is luncur's lifecycle intent:
// renting -> active -> destroyed.
type GPUInstance struct {
	ID          int64
	Provider    string // "vastai", "nebius"
	ExternalRef string // provider's contract/instance id (vast.ai contract ints, Nebius "computeinstance-." ids)
	Label       string
	GPUName     string
	NumGPUs     int
	Status      string // renting|active|destroyed
	CreatedAt   string
}

// Repository persists rented GPU cloud instances.
type Repository interface {
	Create(ctx context.Context, provider, externalRef, label, gpuName string, numGPUs int, status string) (GPUInstance, error)
	Get(ctx context.Context, id int64) (GPUInstance, error)
	List(ctx context.Context) ([]GPUInstance, error)
	MarkDestroyed(ctx context.Context, id int64) error
}
