package domain

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	env                    string
	project, app, hostname string
	info                   client.DomainInfo
	domains                []client.DomainInfo
	err                    error
	addCalled              bool
	listCalled             bool
	deleteCalled           bool
	retryCalled            bool
}

func (f *fakeClient) SetEnv(env string) *client.Client {
	f.env = env
	return nil
}

func (f *fakeClient) AddDomain(project, app, hostname string) (client.DomainInfo, error) {
	f.addCalled = true
	f.project, f.app, f.hostname = project, app, hostname
	return f.info, f.err
}

func (f *fakeClient) ListDomains(project, app string) ([]client.DomainInfo, error) {
	f.listCalled = true
	f.project, f.app = project, app
	return f.domains, f.err
}

func (f *fakeClient) DeleteDomain(project, app, hostname string) error {
	f.deleteCalled = true
	f.project, f.app, f.hostname = project, app, hostname
	return f.err
}

func (f *fakeClient) RetryDomain(project, app, hostname string) error {
	f.retryCalled = true
	f.project, f.app, f.hostname = project, app, hostname
	return f.err
}

func TestServiceAddSetsEnvThenCallsClient(t *testing.T) {
	fc := &fakeClient{info: client.DomainInfo{Hostname: "www.example.com"}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Add("proj", "prod", "web", "www.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got != fc.info {
		t.Fatalf("info = %+v", got)
	}
	if fc.env != "prod" || !fc.addCalled || fc.project != "proj" || fc.app != "web" || fc.hostname != "www.example.com" {
		t.Fatalf("call = env=%q add=%v %s/%s/%s", fc.env, fc.addCalled, fc.project, fc.app, fc.hostname)
	}
}

func TestServiceListSetsEnvThenCallsClient(t *testing.T) {
	fc := &fakeClient{domains: []client.DomainInfo{{Hostname: "www.example.com", CertStatus: "issued"}}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List("proj", "prod", "web")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.domains) {
		t.Fatalf("domains = %+v", got)
	}
	if fc.env != "prod" || !fc.listCalled || fc.project != "proj" || fc.app != "web" {
		t.Fatalf("call = env=%q list=%v %s/%s", fc.env, fc.listCalled, fc.project, fc.app)
	}
}

func TestServiceRemoveSetsEnvThenCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Remove("proj", "prod", "web", "www.example.com"); err != nil {
		t.Fatal(err)
	}
	if fc.env != "prod" || !fc.deleteCalled || fc.project != "proj" || fc.app != "web" || fc.hostname != "www.example.com" {
		t.Fatalf("call = env=%q delete=%v %s/%s/%s", fc.env, fc.deleteCalled, fc.project, fc.app, fc.hostname)
	}
}

func TestServiceRetrySetsEnvThenCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Retry("proj", "prod", "web", "www.example.com"); err != nil {
		t.Fatal(err)
	}
	if fc.env != "prod" || !fc.retryCalled || fc.project != "proj" || fc.app != "web" || fc.hostname != "www.example.com" {
		t.Fatalf("call = env=%q retry=%v %s/%s/%s", fc.env, fc.retryCalled, fc.project, fc.app, fc.hostname)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.Add("proj", "", "web", "www.example.com"); !errors.Is(err, wantErr) {
		t.Fatalf("add err = %v", err)
	}
	if _, err := svc.List("proj", "", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Remove("proj", "", "web", "www.example.com"); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
	if err := svc.Retry("proj", "", "web", "www.example.com"); !errors.Is(err, wantErr) {
		t.Fatalf("retry err = %v", err)
	}
	if fc.addCalled || fc.listCalled || fc.deleteCalled || fc.retryCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Add("proj", "", "web", "www.example.com"); !errors.Is(err, wantErr) {
		t.Fatalf("add err = %v", err)
	}
	if _, err := svc.List("proj", "", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Remove("proj", "", "web", "www.example.com"); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
	if err := svc.Retry("proj", "", "web", "www.example.com"); !errors.Is(err, wantErr) {
		t.Fatalf("retry err = %v", err)
	}
}
