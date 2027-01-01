package services

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSettings map[string]string

func (f fakeSettings) GetSetting(_ context.Context, key string) (string, error) {
	if v, ok := f[key]; ok {
		return v, nil
	}
	return "", context.Canceled
}

type fakeSecrets map[string]string

func (f fakeSecrets) ReadSecret(key string) (string, error) {
	if v, ok := f[key]; ok {
		return v, nil
	}
	return "", context.Canceled
}

func TestNotificationServiceFilterAndSend(t *testing.T) {
	var got string
	var mu sync.Mutex
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = string(b)
		mu.Unlock()
		w.WriteHeader(200)
		close(done)
	}))
	defer srv.Close()
	svc := NewService(Dependencies{
		Settings: fakeSettings{
			"notify_format": "generic",
			"notify_events": "deploy_failed",
		},
		Secrets:    fakeSecrets{"notify_url": srv.URL},
		HTTPClient: func() *http.Client { return srv.Client() },
		Now:        func() time.Time { return time.Unix(1700000000, 0) },
	})
	svc.Notify(Event{Event: "deploy_success", Project: "p", App: "a"})
	select {
	case <-done:
		t.Fatal("unsubscribed event sent")
	case <-time.After(50 * time.Millisecond):
	}
	svc.Notify(Event{Event: "deploy_failed", Project: "p", App: "a", DeployID: "d", Seq: 2, Err: "boom"})
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("notification not sent")
	}
	mu.Lock()
	body := got
	mu.Unlock()
	if !strings.Contains(body, `"event":"deploy_failed"`) || !strings.Contains(body, `"status":"failed"`) {
		t.Fatalf("body = %s", body)
	}
}

func TestNotificationPureFormatting(t *testing.T) {
	if !ValidEvents("deploy_failed, cert_failed") || ValidEvents("bogus") || !Formats["email"] {
		t.Fatal("validation mismatch")
	}
	b, err := BuildPayload("slack", "", Event{Event: "deploy_success", Project: "p", App: "a", Seq: 1}, time.Now())
	if err != nil || !strings.Contains(string(b), "p/a deploy #1 live") {
		t.Fatalf("payload = %s err=%v", b, err)
	}
	if _, err := BuildPayload("bogus", "", Event{}, time.Now()); err == nil {
		t.Fatal("unknown format accepted")
	}
}
