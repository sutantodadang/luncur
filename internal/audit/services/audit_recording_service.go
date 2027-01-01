package services

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
)

const defaultAuditRetentionDays = 90

// AuditRecordingService applies retention policy after persisting a record.
type AuditRecordingService struct {
	repository repositories.AuditRepository
	settings   SettingsReader
	now        func() time.Time
}

func NewAuditRecordingService(repository repositories.AuditRepository, settings SettingsReader) *AuditRecordingService {
	return &AuditRecordingService{repository: repository, settings: settings, now: time.Now}
}

// Record appends one event and prunes rows expired by audit_retention_days.
// A nil/zero/invalid setting defaults to 90 days; explicit 0 keeps forever.
func (s *AuditRecordingService) Record(ctx context.Context, record Record) error {
	if err := s.repository.Append(ctx, record.Email, record.Action, record.Target); err != nil {
		return err
	}
	days := s.retentionDays()
	if days <= 0 {
		return nil
	}
	before := s.now().UTC().AddDate(0, 0, -days)
	if _, err := s.repository.Prune(ctx, before); err != nil {
		return fmt.Errorf("prune audit log: %w", err)
	}
	return nil
}

func (s *AuditRecordingService) List(ctx context.Context, query repositories.Query) ([]repositories.Entry, error) {
	return s.repository.List(ctx, query)
}

func (s *AuditRecordingService) retentionDays() int {
	if s.settings == nil {
		return defaultAuditRetentionDays
	}
	v, err := s.settings.GetSetting("audit_retention_days")
	if err != nil {
		return defaultAuditRetentionDays
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return defaultAuditRetentionDays
	}
	return n
}
