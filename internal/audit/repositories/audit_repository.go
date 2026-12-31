// Package repositories defines audit persistence contracts and providers.
package repositories

import (
	"context"
	"time"
)

// Entry is one recorded mutating request: who did what, to what, when.
type Entry struct {
	ID        int64
	CreatedAt string
	UserEmail string
	Action    string
	Target    string
}

// Query bounds audit listing. Limit <= 0 or > 200 is capped to 200 by
// providers returning the same newest-first order.
type Query struct {
	Limit    int
	Offset   int
	User     string
	Contains string
}

// AuditRepository is the persistence boundary for audit history.
type AuditRepository interface {
	Append(ctx context.Context, email, action, target string) error
	List(ctx context.Context, query Query) ([]Entry, error)
	Prune(ctx context.Context, before time.Time) (int64, error)
}
