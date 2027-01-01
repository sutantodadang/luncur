package volume

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	project, app, name, path string
	sizeGB                   int
	purge                    bool
	info                     client.VolumeInfo
	volumes                  []client.VolumeInfo
	err                      error
	addCalled                bool
	listCalled               bool
	removeCalled             bool
}

func (f *fakeClient) AddVolume(project, app, name, path string, sizeGB int) (client.VolumeInfo, error) {
	f.addCalled = true
	f.project, f.app, f.name, f.path, f.sizeGB = project, app, name, path, sizeGB
	return f.info, f.err
}

func (f *fakeClient) ListVolumes(project, app string) ([]client.VolumeInfo, error) {
	f.listCalled = true
	f.project, f.app = project, app
	return f.volumes, f.err
}

func (f *fakeClient) RemoveVolume(project, app, name string, purge bool) error {
	f.removeCalled = true
	f.project, f.app, f.name, f.purge = project, app, name, purge
	return f.err
}

func TestServiceAddCallsClient(t *testing.T) {
	fc := &fakeClient{info: client.VolumeInfo{Name: "data", Path: "/data", SizeGB: 5}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Add("proj", "web", "data", "/data", 5)
	if err != nil {
		t.Fatal(err)
	}
	if got != fc.info {
		t.Fatalf("info = %+v", got)
	}
	if !fc.addCalled || fc.project != "proj" || fc.app != "web" || fc.name != "data" || fc.path != "/data" || fc.sizeGB != 5 {
		t.Fatalf("call = add=%v %s/%s/%s/%s %d", fc.addCalled, fc.project, fc.app, fc.name, fc.path, fc.sizeGB)
	}
}

func TestServiceListCallsClient(t *testing.T) {
	fc := &fakeClient{volumes: []client.VolumeInfo{{Name: "data", Path: "/data", SizeGB: 5}}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List("proj", "web")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.volumes) {
		t.Fatalf("volumes = %+v", got)
	}
	if !fc.listCalled || fc.project != "proj" || fc.app != "web" {
		t.Fatalf("call = list=%v %s/%s", fc.listCalled, fc.project, fc.app)
	}
}

func TestServiceRemovePassesPurge(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Remove("proj", "web", "data", true); err != nil {
		t.Fatal(err)
	}
	if !fc.removeCalled || fc.project != "proj" || fc.app != "web" || fc.name != "data" || !fc.purge {
		t.Fatalf("call = remove=%v %s/%s/%s purge=%v", fc.removeCalled, fc.project, fc.app, fc.name, fc.purge)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.Add("proj", "web", "", "/data", 5); !errors.Is(err, wantErr) {
		t.Fatalf("add err = %v", err)
	}
	if _, err := svc.List("proj", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Remove("proj", "web", "data", false); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
	if fc.addCalled || fc.listCalled || fc.removeCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Add("proj", "web", "", "/data", 5); !errors.Is(err, wantErr) {
		t.Fatalf("add err = %v", err)
	}
	if _, err := svc.List("proj", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Remove("proj", "web", "data", false); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
}
