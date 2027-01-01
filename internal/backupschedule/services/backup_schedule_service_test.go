package services

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
)

type fakeBackup struct {
	due    bool
	dueErr error

	createCalled  bool
	createUpload  bool
	createWarn    []string
	createErr     error
	pruneCalled   bool
	pruneErr      error
	createDone    chan struct{}
	createCounter int
}

func (f *fakeBackup) ScheduledDue(context.Context) (bool, error) {
	return f.due, f.dueErr
}

func (f *fakeBackup) Create(_ context.Context, upload bool) (repositories.Backup, []string, error) {
	f.createCalled = true
	f.createUpload = upload
	if f.createDone != nil {
		f.createCounter++
		f.createDone <- struct{}{}
	}
	return repositories.Backup{}, f.createWarn, f.createErr
}

func (f *fakeBackup) Prune(context.Context) (int, error) {
	f.pruneCalled = true
	return 0, f.pruneErr
}

type fakeTicker struct {
	ch      chan time.Time
	stopped bool
}

func (f *fakeTicker) Chan() <-chan time.Time { return f.ch }
func (f *fakeTicker) Stop()                  { f.stopped = true }

type fakeClock struct {
	ticker   *fakeTicker
	interval time.Duration
}

func (f *fakeClock) NewTicker(d time.Duration) Ticker {
	f.interval = d
	return f.ticker
}

func TestRunOnceSkipsWhenNotDue(t *testing.T) {
	backup := &fakeBackup{due: false}
	var logs []string
	var notifications []Notification
	svc := NewService(Dependencies{
		Backup: backup,
		Logf:   func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
		Notify: func(n Notification) { notifications = append(notifications, n) },
	})
	svc.RunOnce(context.Background())
	if backup.createCalled || backup.pruneCalled {
		t.Fatalf("create=%v prune=%v, want neither", backup.createCalled, backup.pruneCalled)
	}
	if len(logs) != 0 || len(notifications) != 0 {
		t.Fatalf("logs=%v notifications=%v, want none", logs, notifications)
	}
}

func TestRunOnceDueCreatesUploadsAndPrunes(t *testing.T) {
	backup := &fakeBackup{due: true}
	var logs []string
	var notifications []Notification
	svc := NewService(Dependencies{
		Backup: backup,
		Logf:   func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
		Notify: func(n Notification) { notifications = append(notifications, n) },
	})
	svc.RunOnce(context.Background())
	if !backup.createCalled || !backup.createUpload {
		t.Fatalf("create called=%v upload=%v, want create with upload", backup.createCalled, backup.createUpload)
	}
	if !backup.pruneCalled {
		t.Fatal("prune not called")
	}
	if len(logs) != 0 || len(notifications) != 0 {
		t.Fatalf("logs=%v notifications=%v, want none", logs, notifications)
	}
}

func TestRunOnceCreateFailureNotifies(t *testing.T) {
	backup := &fakeBackup{due: true, createErr: errors.New("no data dir")}
	var logs []string
	var notifications []Notification
	svc := NewService(Dependencies{
		Backup: backup,
		Logf:   func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
		Notify: func(n Notification) { notifications = append(notifications, n) },
	})
	svc.RunOnce(context.Background())
	if !reflect.DeepEqual(logs, []string{"scheduled backup: no data dir"}) {
		t.Fatalf("logs = %v", logs)
	}
	want := []Notification{{Event: "backup_failed", Project: "system", App: "backup", Err: "no data dir"}}
	if !reflect.DeepEqual(notifications, want) {
		t.Fatalf("notifications = %+v, want %+v", notifications, want)
	}
	if !backup.pruneCalled {
		t.Fatal("prune not called after create failure")
	}
}

func TestRunOnceWarningsLogged(t *testing.T) {
	backup := &fakeBackup{due: true, createWarn: []string{"db1: pod gone", "s3 upload: denied"}}
	var logs []string
	var notifications []Notification
	svc := NewService(Dependencies{
		Backup: backup,
		Logf:   func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
		Notify: func(n Notification) { notifications = append(notifications, n) },
	})
	svc.RunOnce(context.Background())
	wantLogs := []string{"scheduled backup warnings: [db1: pod gone s3 upload: denied]"}
	if !reflect.DeepEqual(logs, wantLogs) {
		t.Fatalf("logs = %v, want %v", logs, wantLogs)
	}
	if len(notifications) != 0 {
		t.Fatalf("notifications = %+v, want none", notifications)
	}
}

func TestRunOnceDueErrorLogsAndStops(t *testing.T) {
	backup := &fakeBackup{due: true, dueErr: errors.New("db down")}
	var logs []string
	svc := NewService(Dependencies{
		Backup: backup,
		Logf:   func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	svc.RunOnce(context.Background())
	if !reflect.DeepEqual(logs, []string{"backup schedule: db down"}) {
		t.Fatalf("logs = %v", logs)
	}
	if backup.createCalled || backup.pruneCalled {
		t.Fatalf("create=%v prune=%v, want neither", backup.createCalled, backup.pruneCalled)
	}
}

func TestRunLoopTicksAndStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	backup := &fakeBackup{due: false}
	ticker := &fakeTicker{ch: make(chan time.Time)}
	clock := &fakeClock{ticker: ticker}
	svc := NewService(Dependencies{Backup: backup, Clock: clock})
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.Run(ctx)
	}()

	ticker.ch <- time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if clock.interval != time.Hour {
		t.Fatalf("interval = %v, want 1h", clock.interval)
	}
	if !ticker.stopped {
		t.Fatal("ticker not stopped")
	}
}

func TestRunLoopExecutesTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ticker := &fakeTicker{ch: make(chan time.Time, 1)}
	backup := &fakeBackup{due: true, createDone: make(chan struct{}, 1)}
	svc := NewService(Dependencies{Backup: backup, Clock: &fakeClock{ticker: ticker}})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		svc.Run(ctx)
	}()

	ticker.ch <- time.Now()
	select {
	case <-backup.createDone:
	case <-time.After(2 * time.Second):
		t.Fatal("tick did not run RunOnce")
	}
	cancel()
	wg.Wait()
}

func TestRunLoopCancelBeforeTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ticker := &fakeTicker{ch: make(chan time.Time)}
	svc := NewService(Dependencies{Backup: &fakeBackup{}, Clock: &fakeClock{ticker: ticker}})
	svc.Run(ctx)
	if !ticker.stopped {
		t.Fatal("ticker not stopped")
	}
}
