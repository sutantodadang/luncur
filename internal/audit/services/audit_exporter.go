package services

import "context"

// AuditExporter forwards audit records to an optional external backend.
// Implementations perform one attempt; retries and concurrency bounds are
// owned by ExportingAuditService.
type AuditExporter interface {
	Export(ctx context.Context, record Record) error
}
