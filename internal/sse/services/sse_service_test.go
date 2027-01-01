package services

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type flushRecorder struct {
	bytes.Buffer
	flushes int
}

func (f *flushRecorder) Flush() { f.flushes++ }

type plainWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (p *plainWriter) Header() http.Header { return p.header }
func (p *plainWriter) Write(b []byte) (int, error) {
	return p.body.Write(b)
}
func (p *plainWriter) WriteHeader(status int) { p.status = status }

func TestStart(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	fl, ok := Start(rec)
	if !ok || fl == nil {
		t.Fatalf("Start() = %v, %v; want flusher, true", fl, ok)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q", got)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}

	plain := &plainWriter{header: http.Header{}}
	fl, ok = Start(plain)
	if ok || fl != nil {
		t.Fatalf("Start(non-flusher) = %v, %v; want nil, false", fl, ok)
	}
	if plain.status != 0 || plain.body.Len() != 0 {
		t.Fatalf("Start(non-flusher) wrote status=%d body=%q", plain.status, plain.body.String())
	}
	if len(plain.header) != 0 {
		t.Fatalf("Start(non-flusher) mutated headers: %v", plain.header)
	}
}

func TestDataEndFraming(t *testing.T) {
	t.Parallel()
	rec := &flushRecorder{}
	Data(rec, rec, "line\r\n")
	if got, want := rec.String(), "data: line\n\n"; got != want {
		t.Fatalf("Data body = %q, want %q", got, want)
	}
	if rec.flushes != 1 {
		t.Fatalf("flushes after Data = %d, want 1", rec.flushes)
	}
	End(rec, rec, "done")
	if got, want := rec.String(), "data: line\n\nevent: end\ndata: done\n\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	if rec.flushes != 2 {
		t.Fatalf("flushes after End = %d, want 2", rec.flushes)
	}
}

func TestFollowPollsFromOffsetAndDrainsPartial(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte("one\ntwo\npar"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &flushRecorder{}
	ctx := context.Background()
	calls := 0
	afterCalls := 0
	var intervals []time.Duration
	f := Follower{
		Interval: 7 * time.Millisecond,
		After: func(d time.Duration) <-chan time.Time {
			afterCalls++
			intervals = append(intervals, d)
			if afterCalls == 1 {
				fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
				if err != nil {
					t.Error(err)
				} else {
					fh.WriteString("tial\nthree\n")
					fh.Close()
				}
			}
			ch := make(chan time.Time, 1)
			ch <- time.Now()
			return ch
		},
	}
	f.Follow(rec, rec, ctx, path, func() (bool, string) {
		calls++
		if calls >= 2 {
			return true, "ok"
		}
		return false, ""
	})
	want := "data: one\n\ndata: two\n\ndata: partial\n\ndata: three\n\nevent: end\ndata: ok\n\n"
	if got := rec.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	if afterCalls != 1 {
		t.Fatalf("After calls = %d, want 1", afterCalls)
	}
	if len(intervals) != 1 || intervals[0] != 7*time.Millisecond {
		t.Fatalf("poll intervals = %v, want [7ms]", intervals)
	}
	if rec.flushes != 5 {
		t.Fatalf("flushes = %d, want 5", rec.flushes)
	}
}

func TestFollowEmitsTrailingPartialOnDone(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte("tail"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &flushRecorder{}
	f := Follower{After: func(time.Duration) <-chan time.Time {
		t.Fatal("After called when done immediately")
		return nil
	}}
	f.Follow(rec, rec, context.Background(), path, func() (bool, string) {
		return true, "failed"
	})
	want := "data: tail\n\nevent: end\ndata: failed\n\n"
	if got := rec.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestFollowMissingFileAppears(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "log")
	rec := &flushRecorder{}
	calls := 0
	f := Follower{After: func(time.Duration) <-chan time.Time {
		if err := os.WriteFile(path, []byte("late\n"), 0o600); err != nil {
			t.Error(err)
		}
		ch := make(chan time.Time, 1)
		ch <- time.Now()
		return ch
	}}
	f.Follow(rec, rec, context.Background(), path, func() (bool, string) {
		calls++
		if calls >= 2 {
			return true, "failed"
		}
		return false, ""
	})
	want := "data: late\n\nevent: end\ndata: failed\n\n"
	if got := rec.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestFollowStopsOnContextCancel(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := &flushRecorder{}
	f := Follower{After: func(time.Duration) <-chan time.Time {
		return make(chan time.Time)
	}}
	f.Follow(rec, rec, ctx, path, func() (bool, string) {
		return false, ""
	})
	if got, want := rec.String(), "data: x\n\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	if strings.Contains(rec.String(), "event: end") {
		t.Fatalf("unexpected end event on cancel: %q", rec.String())
	}
}
