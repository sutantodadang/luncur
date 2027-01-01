package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
)

type fakeAuditRepository struct {
	appended  []string
	pruned    []time.Time
	entries   []repositories.Entry
	appendErr error
	pruneErr  error
	listErr   error
	lastQuery repositories.Query
}

func (f *fakeAuditRepository) Append(_ context.Context, email, action, target string) error {
	if f.appendErr != nil {
		return f.appendErr
	}
	f.appended = append(f.appended, email+"|"+action+"|"+target)
	return nil
}

func (f *fakeAuditRepository) List(_ context.Context, q repositories.Query) ([]repositories.Entry, error) {
	f.lastQuery = q
	return f.entries, f.listErr
}

func (f *fakeAuditRepository) Prune(_ context.Context, before time.Time) (int64, error) {
	if f.pruneErr != nil {
		return 0, f.pruneErr
	}
	f.pruned = append(f.pruned, before)
	return 1, nil
}

type fakeSettings map[string]string

func (s fakeSettings) GetSetting(key string) (string, error) {
	if v, ok := s[key]; ok {
		return v, nil
	}
	return "", errors.New("missing")
}

func TestAuditRecordingServiceRecordAndDefaultRetention(t *testing.T) {
	repo := &fakeAuditRepository{}
	service := NewAuditRecordingService(repo, nil)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	if err := service.Record(context.Background(), Record{Email: "a@b.co", Action: "POST /v1/projects", Target: "/v1/projects"}); err != nil {
		t.Fatal(err)
	}
	if len(repo.appended) != 1 || repo.appended[0] != "a@b.co|POST /v1/projects|/v1/projects" {
		t.Fatalf("appended = %+v", repo.appended)
	}
	if len(repo.pruned) != 1 || !repo.pruned[0].Equal(now.AddDate(0, 0, -90)) {
		t.Fatalf("pruned = %+v", repo.pruned)
	}
}

func TestAuditRecordingServiceRetentionZeroAndSettings(t *testing.T) {
	repo := &fakeAuditRepository{}
	service := NewAuditRecordingService(repo, fakeSettings{"audit_retention_days": "0"})
	if err := service.Record(context.Background(), Record{Email: "a@b.co"}); err != nil {
		t.Fatal(err)
	}
	if len(repo.pruned) != 0 {
		t.Fatalf("retention 0 pruned: %+v", repo.pruned)
	}
	// Invalid values fall back to the 90-day default.
	repo = &fakeAuditRepository{}
	service = NewAuditRecordingService(repo, fakeSettings{"audit_retention_days": "bad"})
	if err := service.Record(context.Background(), Record{Email: "a@b.co"}); err != nil {
		t.Fatal(err)
	}
	if len(repo.pruned) != 1 {
		t.Fatalf("invalid retention did not prune: %+v", repo.pruned)
	}
}

func TestAuditRecordingServiceErrorsAndList(t *testing.T) {
	appendErr := errors.New("append failed")
	service := NewAuditRecordingService(&fakeAuditRepository{appendErr: appendErr}, nil)
	if err := service.Record(context.Background(), Record{Email: "a@b.co"}); !errors.Is(err, appendErr) {
		t.Fatalf("append error = %v", err)
	}
	pruneRepo := &fakeAuditRepository{pruneErr: errors.New("prune failed")}
	service = NewAuditRecordingService(pruneRepo, nil)
	if err := service.Record(context.Background(), Record{Email: "a@b.co"}); err == nil {
		t.Fatal("expected prune error")
	}
	listRepo := &fakeAuditRepository{entries: []repositories.Entry{{ID: 1, UserEmail: "a@b.co"}}}
	service = NewAuditRecordingService(listRepo, nil)
	got, err := service.List(context.Background(), repositories.Query{Limit: 5, User: "a@b.co"})
	if err != nil || len(got) != 1 || got[0].ID != 1 || listRepo.lastQuery.Limit != 5 || listRepo.lastQuery.User != "a@b.co" {
		t.Fatalf("list = %+v, %v, query=%+v", got, err, listRepo.lastQuery)
	}
}
