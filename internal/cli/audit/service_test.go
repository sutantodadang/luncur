package audit

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	entries  []client.AuditEntry
	err      error
	called   bool
	limit    int
	offset   int
	user     string
	contains string
}

func (f *fakeClient) AuditList(limit, offset int, user, contains string) ([]client.AuditEntry, error) {
	f.called = true
	f.limit, f.offset, f.user, f.contains = limit, offset, user, contains
	return f.entries, f.err
}

func TestServiceListCallsClient(t *testing.T) {
	fc := &fakeClient{entries: []client.AuditEntry{{ID: 3, Action: "POST /v1/projects"}}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List(10, 20, "a@b.co", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.entries) {
		t.Fatalf("entries = %+v", got)
	}
	if !fc.called || fc.limit != 10 || fc.offset != 20 || fc.user != "a@b.co" || fc.contains != "proj" {
		t.Fatalf("call = called=%v limit=%d offset=%d user=%q contains=%q", fc.called, fc.limit, fc.offset, fc.user, fc.contains)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.List(50, 0, "", ""); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v", err)
	}
	if fc.called {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.List(50, 0, "", ""); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v", err)
	}
}
