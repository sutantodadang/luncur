package services

import (
	"context"
	"log"
	"sync/atomic"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
)

// ExportOptions bounds asynchronous external audit forwarding.
type ExportOptions struct {
	MaxInFlight int
	Attempts    int
	Timeout     time.Duration
	Backoff     time.Duration
}

func normalizeExportOptions(o ExportOptions) ExportOptions {
	if o.MaxInFlight <= 0 {
		o.MaxInFlight = 4
	}
	if o.MaxInFlight > 64 {
		o.MaxInFlight = 64
	}
	if o.Attempts <= 0 {
		o.Attempts = 3
	}
	if o.Attempts > 10 {
		o.Attempts = 10
	}
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	if o.Backoff <= 0 {
		o.Backoff = 100 * time.Millisecond
	}
	return o
}

// ExportingAuditService persists locally and forwards a copy to an optional
// external exporter without blocking the request path. When all bounded
// in-flight slots are full, the export is dropped and logged rather than
// queuing unbounded memory.
type ExportingAuditService struct {
	local    AuditService
	exporter AuditExporter
	opts     ExportOptions
	slots    chan struct{}
	dropped  atomic.Uint64
}

func NewExportingAuditService(local AuditService, exporter AuditExporter, opts ExportOptions) *ExportingAuditService {
	opts = normalizeExportOptions(opts)
	return &ExportingAuditService{
		local:    local,
		exporter: exporter,
		opts:     opts,
		slots:    make(chan struct{}, opts.MaxInFlight),
	}
}

func (s *ExportingAuditService) Record(ctx context.Context, record Record) error {
	if err := s.local.Record(ctx, record); err != nil {
		return err
	}
	if s.exporter == nil {
		return nil
	}
	select {
	case s.slots <- struct{}{}:
	default:
		s.dropped.Add(1)
		log.Printf("audit export skipped: %d in-flight exports already running", s.opts.MaxInFlight)
		return nil
	}
	go s.export(record)
	return nil
}

func (s *ExportingAuditService) List(ctx context.Context, query repositories.Query) ([]repositories.Entry, error) {
	return s.local.List(ctx, query)
}

func (s *ExportingAuditService) export(record Record) {
	defer func() { <-s.slots }()
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	var err error
	for attempt := 1; attempt <= s.opts.Attempts; attempt++ {
		if err = s.exporter.Export(ctx, record); err == nil {
			return
		}
		if attempt == s.opts.Attempts {
			break
		}
		delay := s.opts.Backoff * time.Duration(1<<uint(attempt-1))
		if delay > s.opts.Timeout {
			delay = s.opts.Timeout
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			log.Printf("audit export stopped: %v", ctx.Err())
			return
		case <-timer.C:
		}
	}
	log.Printf("audit export failed after %d attempts: %v", s.opts.Attempts, err)
}

// Dropped reports exports skipped because the concurrency bound was saturated.
func (s *ExportingAuditService) Dropped() uint64 { return s.dropped.Load() }
