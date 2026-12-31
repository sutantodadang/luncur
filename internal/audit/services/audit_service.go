// Package services contains audit recording and retention policy.
package services

import (
	"context"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
)

// Record is one audit event to persist.
type Record struct {
	Email  string
	Action string
	Target string
}

// AuditService is the application boundary for recording, listing and
// retaining audit history.
type AuditService interface {
	Record(ctx context.Context, record Record) error
	List(ctx context.Context, query repositories.Query) ([]repositories.Entry, error)
}
