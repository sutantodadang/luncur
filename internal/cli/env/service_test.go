package env

import (
	"errors"
	"reflect"
	"testing"
)

type fakeClient struct {
	project, app, key, value, dotenv string
	env                              map[string]string
	count                            int
	err                              error
	called                           string
}

func (f *fakeClient) EnvSet(project, app, key, value string) error {
	f.called = "set"
	f.project, f.app, f.key, f.value = project, app, key, value
	return f.err
}

func (f *fakeClient) EnvUnset(project, app, key string) error {
	f.called = "unset"
	f.project, f.app, f.key = project, app, key
	return f.err
}

func (f *fakeClient) EnvList(project, app string) (map[string]string, error) {
	f.called = "list"
	f.project, f.app = project, app
	return f.env, f.err
}

func (f *fakeClient) EnvPush(project, app, dotenv string) (int, error) {
	f.called = "push"
	f.project, f.app, f.dotenv = project, app, dotenv
	return f.count, f.err
}

func TestServiceSetCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Set("proj", "web", "K", "v"); err != nil {
		t.Fatal(err)
	}
	if fc.called != "set" || fc.project != "proj" || fc.app != "web" || fc.key != "K" || fc.value != "v" {
		t.Fatalf("call = %+v", fc)
	}
}

func TestServiceUnsetCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Unset("proj", "web", "K"); err != nil {
		t.Fatal(err)
	}
	if fc.called != "unset" || fc.project != "proj" || fc.app != "web" || fc.key != "K" {
		t.Fatalf("call = %+v", fc)
	}
}

func TestServiceListCallsClient(t *testing.T) {
	fc := &fakeClient{env: map[string]string{"K": "v"}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List("proj", "web")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.env) {
		t.Fatalf("env = %+v", got)
	}
	if fc.called != "list" || fc.project != "proj" || fc.app != "web" {
		t.Fatalf("call = %+v", fc)
	}
}

func TestServicePushCallsClient(t *testing.T) {
	fc := &fakeClient{count: 3}
	svc := NewService(func() (Client, error) { return fc, nil })
	n, err := svc.Push("proj", "web", "A=1\nB=2\n")
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("count = %d", n)
	}
	if fc.called != "push" || fc.project != "proj" || fc.app != "web" || fc.dotenv != "A=1\nB=2\n" {
		t.Fatalf("call = %+v", fc)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if err := svc.Set("proj", "web", "K", "v"); !errors.Is(err, wantErr) {
		t.Fatalf("set err = %v", err)
	}
	if err := svc.Unset("proj", "web", "K"); !errors.Is(err, wantErr) {
		t.Fatalf("unset err = %v", err)
	}
	if _, err := svc.List("proj", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Push("proj", "web", "K=v"); !errors.Is(err, wantErr) {
		t.Fatalf("push err = %v", err)
	}
	if fc.called != "" {
		t.Fatalf("API must not be called without a client, called %q", fc.called)
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Set("proj", "web", "K", "v"); !errors.Is(err, wantErr) {
		t.Fatalf("set err = %v", err)
	}
	if err := svc.Unset("proj", "web", "K"); !errors.Is(err, wantErr) {
		t.Fatalf("unset err = %v", err)
	}
	if _, err := svc.List("proj", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Push("proj", "web", "K=v"); !errors.Is(err, wantErr) {
		t.Fatalf("push err = %v", err)
	}
}
