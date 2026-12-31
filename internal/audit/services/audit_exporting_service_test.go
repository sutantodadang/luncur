package services

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/audit/repositories"
)

type fakeLocalService struct {
	mu      sync.Mutex
	records []Record
	entries []repositories.Entry
	err     error
}

func (f *fakeLocalService) Record(_ context.Context, r Record) error {
	if f.err != nil {
		return f.err
	}
	f.mu.Lock()
	f.records = append(f.records, r)
	f.mu.Unlock()
	return nil
}

func (f *fakeLocalService) List(_ context.Context, _ repositories.Query) ([]repositories.Entry, error) {
	return f.entries, nil
}

type fakeExporter struct {
	mu      sync.Mutex
	records []Record
	calls   int
	failN   int
	started chan struct{}
	block   chan struct{}
	done    chan struct{}
}

func (f *fakeExporter) Export(_ context.Context, r Record) error {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.mu.Unlock()
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
	}
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if call <= f.failN {
		return errors.New("collector unavailable")
	}
	f.records = append(f.records, r)
	if f.done != nil {
		close(f.done)
	}
	return nil
}

func TestExportingAuditServiceExportsAsynchronously(t *testing.T) {
	local := &fakeLocalService{entries: []repositories.Entry{{ID: 1}}}
	exp := &fakeExporter{done: make(chan struct{})}
	service := NewExportingAuditService(local, exp, ExportOptions{})
	rec := Record{Email: "a@b.co", Action: "POST /v1/projects", Target: "/v1/projects"}
	if err := service.Record(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exp.done:
	case <-time.After(time.Second):
		t.Fatal("export did not complete")
	}
	if len(local.records) != 1 || local.records[0] != rec {
		t.Fatalf("local records = %+v", local.records)
	}
	if len(exp.records) != 1 || exp.records[0] != rec {
		t.Fatalf("exported = %+v", exp.records)
	}
	entries, err := service.List(context.Background(), repositories.Query{Limit: 1})
	if err != nil || len(entries) != 1 || entries[0].ID != 1 {
		t.Fatalf("list = %+v, %v", entries, err)
	}
}

func TestExportingAuditServiceRetriesBounded(t *testing.T) {
	exp := &fakeExporter{failN: 2, done: make(chan struct{})}
	service := NewExportingAuditService(&fakeLocalService{}, exp, ExportOptions{Attempts: 3, Backoff: time.Millisecond})
	if err := service.Record(context.Background(), Record{Email: "a@b.co"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exp.done:
	case <-time.After(time.Second):
		t.Fatal("retry export did not complete")
	}
	exp.mu.Lock()
	calls := exp.calls
	exp.mu.Unlock()
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
}

func TestExportingAuditServiceDropsWhenInFlightSaturated(t *testing.T) {
	exp := &fakeExporter{started: make(chan struct{}, 1), block: make(chan struct{}), done: make(chan struct{})}
	service := NewExportingAuditService(&fakeLocalService{}, exp, ExportOptions{MaxInFlight: 1, Attempts: 1})
	if err := service.Record(context.Background(), Record{Email: "first@b.co"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exp.started:
	case <-time.After(time.Second):
		t.Fatal("first export did not start")
	}
	if err := service.Record(context.Background(), Record{Email: "second@b.co"}); err != nil {
		t.Fatal(err)
	}
	if got := service.Dropped(); got != 1 {
		t.Fatalf("Dropped = %d, want 1", got)
	}
	close(exp.block)
	select {
	case <-exp.done:
	case <-time.After(time.Second):
		t.Fatal("first export did not finish")
	}
}

func TestExportingAuditServiceLocalErrorSkipsExport(t *testing.T) {
	local := &fakeLocalService{err: errors.New("db down")}
	exp := &fakeExporter{}
	service := NewExportingAuditService(local, exp, ExportOptions{})
	if err := service.Record(context.Background(), Record{Email: "a@b.co"}); err == nil {
		t.Fatal("expected local error")
	}
	exp.mu.Lock()
	defer exp.mu.Unlock()
	if exp.calls != 0 {
		t.Fatalf("exported after local failure: calls=%d", exp.calls)
	}
}
