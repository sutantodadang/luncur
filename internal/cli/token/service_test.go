package token

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	tokens       []client.TokenInfo
	id           int64
	err          error
	listCalled   bool
	revokeCalled bool
}

func (f *fakeClient) ListTokens() ([]client.TokenInfo, error) {
	f.listCalled = true
	return f.tokens, f.err
}

func (f *fakeClient) RevokeToken(id int64) error {
	f.revokeCalled = true
	f.id = id
	return f.err
}

func TestServiceListCallsClient(t *testing.T) {
	fc := &fakeClient{tokens: []client.TokenInfo{{ID: 3, Name: "ci"}}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.tokens) {
		t.Fatalf("tokens = %+v", got)
	}
	if !fc.listCalled {
		t.Fatal("ListTokens not called")
	}
}

func TestServiceRevokeCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Revoke(42); err != nil {
		t.Fatal(err)
	}
	if !fc.revokeCalled || fc.id != 42 {
		t.Fatalf("call = revoke=%v id=%d", fc.revokeCalled, fc.id)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Revoke(1); !errors.Is(err, wantErr) {
		t.Fatalf("revoke err = %v", err)
	}
	if fc.listCalled || fc.revokeCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Revoke(1); !errors.Is(err, wantErr) {
		t.Fatalf("revoke err = %v", err)
	}
}
