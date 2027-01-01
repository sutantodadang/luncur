package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/aiusage/repositories"
)

type fakeRepo struct {
	addDay      string
	addUserID   int64
	addWorkflow string
	addIn       int64
	addOut      int64
	day         string
	tokens      int64
	since       string
	rows        []repositories.Row
	err         error
	addCalls    int
	listCalls   int
}

func (f *fakeRepo) AddUsage(_ context.Context, day string, userID int64, workflow string, in, out int64) error {
	f.addCalls++
	f.addDay, f.addUserID, f.addWorkflow, f.addIn, f.addOut = day, userID, workflow, in, out
	return f.err
}

func (f *fakeRepo) TokensForDay(_ context.Context, day string) (int64, error) {
	f.day = day
	return f.tokens, f.err
}

func (f *fakeRepo) ListSince(_ context.Context, since string) ([]repositories.Row, error) {
	f.listCalls++
	f.since = since
	return f.rows, f.err
}

func TestServiceUsesUTCClockForAddAndToday(t *testing.T) {
	repo := &fakeRepo{tokens: 42}
	// 2026-01-02 00:30 at UTC+08:00 is still 2026-01-01 in UTC.
	loc := time.FixedZone("UTC+8", 8*3600)
	svc := NewService(repo)
	svc.now = func() time.Time { return time.Date(2026, 1, 2, 0, 30, 0, 0, loc) }
	ctx := context.Background()

	if err := svc.AddUsage(ctx, 7, "chat", 10, 5); err != nil {
		t.Fatal(err)
	}
	if repo.addCalls != 1 || repo.addDay != "2026-01-01" || repo.addUserID != 7 ||
		repo.addWorkflow != "chat" || repo.addIn != 10 || repo.addOut != 5 {
		t.Fatalf("add delegation = %+v calls=%d", repo, repo.addCalls)
	}
	got, err := svc.TokensToday(ctx)
	if err != nil || got != 42 || repo.day != "2026-01-01" {
		t.Fatalf("tokens today = %d, %v day=%q", got, err, repo.day)
	}
}

func TestServiceUsageWindow(t *testing.T) {
	repo := &fakeRepo{rows: []repositories.Row{{Day: "2026-01-10", Workflow: "chat"}}}
	svc := NewService(repo)
	svc.now = func() time.Time { return time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC) }
	ctx := context.Background()

	rows, err := svc.Usage(ctx, 7)
	if err != nil || len(rows) != 1 || rows[0].Day != "2026-01-10" || repo.since != "2026-01-04" {
		t.Fatalf("usage = %+v, %v since=%q", rows, err, repo.since)
	}
	if _, err := svc.Usage(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if repo.since != "2026-01-10" {
		t.Fatalf("days<1 since = %q, want today", repo.since)
	}
	if _, err := svc.Usage(ctx, -3); err != nil || repo.since != "2026-01-10" {
		t.Fatalf("negative days since = %q, err=%v", repo.since, err)
	}
}

func TestServicePropagatesErrors(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeRepo{err: boom}
	svc := NewService(repo)
	ctx := context.Background()

	if err := svc.AddUsage(ctx, 1, "chat", 1, 1); !errors.Is(err, boom) {
		t.Fatalf("add err = %v", err)
	}
	if _, err := svc.TokensToday(ctx); !errors.Is(err, boom) {
		t.Fatalf("today err = %v", err)
	}
	if _, err := svc.Usage(ctx, 2); !errors.Is(err, boom) {
		t.Fatalf("usage err = %v", err)
	}
}
