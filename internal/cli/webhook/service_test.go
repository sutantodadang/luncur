package webhook

import (
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	project, app  string
	info          client.WebhookInfo
	err           error
	enableCalled  bool
	showCalled    bool
	disableCalled bool
}

func (f *fakeClient) WebhookEnable(project, app string) (client.WebhookInfo, error) {
	f.enableCalled = true
	f.project, f.app = project, app
	return f.info, f.err
}

func (f *fakeClient) WebhookShow(project, app string) (client.WebhookInfo, error) {
	f.showCalled = true
	f.project, f.app = project, app
	return f.info, f.err
}

func (f *fakeClient) WebhookDisable(project, app string) error {
	f.disableCalled = true
	f.project, f.app = project, app
	return f.err
}

func TestServiceEnableLoadsServerThenCallsClient(t *testing.T) {
	fc := &fakeClient{info: client.WebhookInfo{Path: "/hooks/apps/proj/g", Secret: "sec"}}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "https://luncur.example", nil },
	)
	info, server, err := svc.Enable("proj", "g")
	if err != nil {
		t.Fatal(err)
	}
	if server != "https://luncur.example" {
		t.Fatalf("server = %q", server)
	}
	if info != fc.info {
		t.Fatalf("info = %+v", info)
	}
	if !fc.enableCalled || fc.project != "proj" || fc.app != "g" {
		t.Fatalf("call = %v %s/%s", fc.enableCalled, fc.project, fc.app)
	}
}

func TestServiceShowLoadsServerThenCallsClient(t *testing.T) {
	fc := &fakeClient{info: client.WebhookInfo{Enabled: true, Path: "/hooks/apps/proj/g"}}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "https://luncur.example", nil },
	)
	info, server, err := svc.Show("proj", "g")
	if err != nil {
		t.Fatal(err)
	}
	if server != "https://luncur.example" || info != fc.info {
		t.Fatalf("got server=%q info=%+v", server, info)
	}
	if !fc.showCalled || fc.project != "proj" || fc.app != "g" {
		t.Fatalf("call = %v %s/%s", fc.showCalled, fc.project, fc.app)
	}
}

func TestServiceDisableDoesNotLoadServer(t *testing.T) {
	fc := &fakeClient{}
	serverCalled := false
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { serverCalled = true; return "", nil },
	)
	if err := svc.Disable("proj", "g"); err != nil {
		t.Fatal(err)
	}
	if serverCalled {
		t.Fatal("disable must not load config")
	}
	if !fc.disableCalled || fc.project != "proj" || fc.app != "g" {
		t.Fatalf("call = %v %s/%s", fc.disableCalled, fc.project, fc.app)
	}
}

func TestServiceServerErrorStopsBeforeClient(t *testing.T) {
	wantErr := errors.New("no config")
	clientCalled := false
	svc := NewService(
		func() (Client, error) { clientCalled = true; return &fakeClient{}, nil },
		func() (string, error) { return "", wantErr },
	)
	if _, _, err := svc.Enable("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if _, _, err := svc.Show("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if clientCalled {
		t.Fatal("client must not be requested after server load error")
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(
		func() (Client, error) { return nil, wantErr },
		func() (string, error) { return "https://luncur.example", nil },
	)
	if _, _, err := svc.Enable("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if _, _, err := svc.Show("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if err := svc.Disable("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if fc.enableCalled || fc.showCalled || fc.disableCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "https://luncur.example", nil },
	)
	if _, _, err := svc.Enable("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("enable err = %v", err)
	}
	if _, _, err := svc.Show("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("show err = %v", err)
	}
	if err := svc.Disable("proj", "g"); !errors.Is(err, wantErr) {
		t.Fatalf("disable err = %v", err)
	}
}
