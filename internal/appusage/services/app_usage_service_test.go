package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/appusage/repositories"
)

type fakeRepo struct {
	upsertAppID  int64
	upsertHour   repositories.UsageHour
	pruneHour    string
	summaryID    int64
	summarySince string
	summary      repositories.UsageSummary
	upsertErr    error
	pruneErr     error
	summaryErr   error
	upsertCalls  int
	pruneCalls   int
	summaryCalls int
}

func (f *fakeRepo) UpsertHour(_ context.Context, appID int64, u repositories.UsageHour) error {
	f.upsertCalls++
	f.upsertAppID, f.upsertHour = appID, u
	return f.upsertErr
}

func (f *fakeRepo) DeleteBefore(_ context.Context, hour string) error {
	f.pruneCalls++
	f.pruneHour = hour
	return f.pruneErr
}

func (f *fakeRepo) SummarySince(_ context.Context, appID int64, since string) (repositories.UsageSummary, error) {
	f.summaryCalls++
	f.summaryID, f.summarySince = appID, since
	return f.summary, f.summaryErr
}

func TestUpsertHourDelegatesThenPrunesThirtyDaysUTC(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo)
	// 2026-02-01 00:30 at UTC+08:00 is still 2026-01-31 in UTC.
	loc := time.FixedZone("UTC+8", 8*3600)
	svc.now = func() time.Time { return time.Date(2026, 2, 1, 0, 30, 0, 0, loc) }

	u := repositories.UsageHour{Hour: "2026-01-31T16", CPUP95Milli: 100, CPUMaxMilli: 150, MemMaxMB: 200, Samples: 60}
	if err := svc.UpsertHour(context.Background(), 7, u); err != nil {
		t.Fatal(err)
	}
	if repo.upsertCalls != 1 || repo.upsertAppID != 7 || repo.upsertHour != u {
		t.Fatalf("upsert delegation = app=%d hour=%+v calls=%d", repo.upsertAppID, repo.upsertHour, repo.upsertCalls)
	}
	if repo.pruneCalls != 1 || repo.pruneHour != "2026-01-01T16" {
		t.Fatalf("prune = %q calls=%d, want 2026-01-01T16", repo.pruneHour, repo.pruneCalls)
	}
}

func TestUpsertHourSkipsPruneOnUpsertError(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{upsertErr: boom}
	svc := NewService(repo)

	if err := svc.UpsertHour(context.Background(), 1, repositories.UsageHour{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if repo.pruneCalls != 0 {
		t.Fatalf("prune called %d times after upsert error", repo.pruneCalls)
	}
}

func TestUpsertHourPropagatesPruneError(t *testing.T) {
	boom := errors.New("prune boom")
	repo := &fakeRepo{pruneErr: boom}
	svc := NewService(repo)

	if err := svc.UpsertHour(context.Background(), 1, repositories.UsageHour{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want prune boom", err)
	}
	if repo.upsertCalls != 1 || repo.pruneCalls != 1 {
		t.Fatalf("calls = upsert %d prune %d", repo.upsertCalls, repo.pruneCalls)
	}
}

func TestSummaryFormatsSinceUTCAndReturnsRepoValue(t *testing.T) {
	want := repositories.UsageSummary{Hours: 8, CPUP95Milli: 100, CPUMaxMilli: 150, MemMaxMB: 200}
	repo := &fakeRepo{summary: want}
	svc := NewService(repo)
	loc := time.FixedZone("UTC-5", -5*3600)
	// 2026-01-31 20:00 at UTC-5 is 2026-02-01 01:00 UTC.
	since := time.Date(2026, 1, 31, 20, 0, 0, 0, loc)

	got, err := svc.Summary(context.Background(), 9, since)
	if err != nil || got != want {
		t.Fatalf("summary = %+v, %v; want %+v", got, err, want)
	}
	if repo.summaryCalls != 1 || repo.summaryID != 9 || repo.summarySince != "2026-02-01T01" {
		t.Fatalf("summary delegation = id=%d since=%q calls=%d", repo.summaryID, repo.summarySince, repo.summaryCalls)
	}
}

func TestSummaryPropagatesError(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{summaryErr: boom}
	svc := NewService(repo)

	if _, err := svc.Summary(context.Background(), 1, time.Now()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}
