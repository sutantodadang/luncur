package services

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeLogsRepo struct {
	pods    []string
	listErr error
	stream  string
	podsErr map[string]bool
}

func (f *fakeLogsRepo) PodsBySelector(context.Context, string, string) ([]string, error) {
	return f.pods, f.listErr
}
func (f *fakeLogsRepo) PodLogStream(_ context.Context, _, pod string, _ bool, _, _ int64) (io.ReadCloser, error) {
	if f.podsErr[pod] {
		return nil, errors.New("boom")
	}
	return io.NopCloser(strings.NewReader(f.stream)), nil
}

func TestParseBoundsAndPods(t *testing.T) {
	cases := []struct {
		query     string
		tail      int64
		since     int64
		wantError bool
	}{
		{"", 0, 0, false},
		{"?tail=5&since=90s", 5, 90, false},
		{"?since=15m", 0, 900, false},
		{"?tail=0", 0, 0, true},
		{"?since=bad", 0, 0, true},
	}
	for _, c := range cases {
		tail, since, err := ParseBounds(httptest.NewRequest("GET", "/x"+c.query, nil))
		if (err != nil) != c.wantError || tail != c.tail || since != c.since {
			t.Fatalf("query %q => tail=%d since=%d err=%v", c.query, tail, since, err)
		}
	}
	repo := &fakeLogsRepo{pods: []string{"p1"}}
	svc := NewService(repo)
	if pods, err := svc.Pods(context.Background(), "ns", "a"); err != nil || len(pods) != 1 {
		t.Fatalf("pods=%v err=%v", pods, err)
	}
	repo.pods = nil
	if _, err := svc.Pods(context.Background(), "ns", "a"); !errors.Is(err, ErrNoPods) {
		t.Fatalf("no pods err=%v", err)
	}
	repo.listErr = errors.New("kube")
	if _, err := svc.Pods(context.Background(), "ns", "a"); !errors.Is(err, ErrPodsUnavailable) {
		t.Fatalf("list err=%v", err)
	}
}

func TestStreamLinesAndErrors(t *testing.T) {
	repo := &fakeLogsRepo{
		pods:    []string{"p1", "bad"},
		stream:  "hello\nworld\n",
		podsErr: map[string]bool{"bad": true},
	}
	svc := NewService(repo)
	var lines []string
	if err := svc.Stream(context.Background(), "ns", repo.pods, false, 0, 0, func(line string) { lines = append(lines, line) }); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "|")
	if !strings.Contains(joined, "[p1] hello") || !strings.Contains(joined, "[bad] error: boom") {
		t.Fatalf("lines = %v", lines)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := svc.Stream(ctx, "ns", repo.pods, true, 0, 0, func(string) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err=%v", err)
	}
}
