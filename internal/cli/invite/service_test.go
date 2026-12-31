package invite

import (
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	project      string
	info         client.InviteInfo
	list         []client.InviteInfo
	err          error
	createCalled bool
	listCalled   bool
	revokeCalled bool
	role, email  string
	revokedToken string
}

func (f *fakeClient) CreateInvite(role, email string) (client.InviteInfo, error) {
	f.createCalled = true
	f.role, f.email = role, email
	return f.info, f.err
}

func (f *fakeClient) ListInvites() ([]client.InviteInfo, error) {
	f.listCalled = true
	return f.list, f.err
}

func (f *fakeClient) RevokeInvite(token string) error {
	f.revokeCalled = true
	f.revokedToken = token
	return f.err
}

func TestServiceCreateLoadsClientThenServer(t *testing.T) {
	fc := &fakeClient{info: client.InviteInfo{Token: "tok", Path: "/invite/tok"}}
	serverCalled := false
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { serverCalled = true; return "https://luncur.example", nil },
	)
	info, server, err := svc.Create("member", "a@b.test")
	if err != nil {
		t.Fatal(err)
	}
	if !serverCalled || server != "https://luncur.example" {
		t.Fatalf("serverCalled=%v server=%q", serverCalled, server)
	}
	if info != fc.info {
		t.Fatalf("info = %+v", info)
	}
	if !fc.createCalled || fc.role != "member" || fc.email != "a@b.test" {
		t.Fatalf("call = %v %q %q", fc.createCalled, fc.role, fc.email)
	}
}

func TestServiceCreateClientErrorStopsBeforeServer(t *testing.T) {
	wantErr := errors.New("not logged in")
	serverCalled := false
	svc := NewService(
		func() (Client, error) { return nil, wantErr },
		func() (string, error) { serverCalled = true; return "", nil },
	)
	if _, _, err := svc.Create("member", ""); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if serverCalled {
		t.Fatal("server must not be loaded after client error")
	}
}

func TestServiceCreateAPIErrorStopsBeforeServer(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	serverCalled := false
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { serverCalled = true; return "", nil },
	)
	if _, _, err := svc.Create("member", ""); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if serverCalled {
		t.Fatal("server must not be loaded after API error")
	}
}

func TestServiceCreateServerError(t *testing.T) {
	wantErr := errors.New("no config")
	fc := &fakeClient{}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "", wantErr },
	)
	if _, _, err := svc.Create("member", ""); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestServiceListAndRevoke(t *testing.T) {
	want := []client.InviteInfo{{Token: "tok1"}}
	fc := &fakeClient{list: want}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "https://luncur.example", nil },
	)
	got, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if !fc.listCalled || len(got) != 1 || got[0] != want[0] {
		t.Fatalf("list = %+v called=%v", got, fc.listCalled)
	}
	if err := svc.Revoke("tok1"); err != nil {
		t.Fatal(err)
	}
	if !fc.revokeCalled || fc.revokedToken != "tok1" {
		t.Fatalf("revoke = %v %q", fc.revokeCalled, fc.revokedToken)
	}
}

func TestServicePropagatesClientError(t *testing.T) {
	wantErr := errors.New("not logged in")
	svc := NewService(
		func() (Client, error) { return nil, wantErr },
		func() (string, error) { return "", nil },
	)
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Revoke("tok1"); !errors.Is(err, wantErr) {
		t.Fatalf("revoke err = %v", err)
	}
}

func TestServiceListAndRevokeAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "", nil },
	)
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Revoke("tok1"); !errors.Is(err, wantErr) {
		t.Fatalf("revoke err = %v", err)
	}
}
