package volume

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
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

func (f *fakeService) Add(project, app, name, path string, sizeGB int) (client.VolumeInfo, error) {
	f.addCalled = true
	f.project, f.app, f.name, f.path, f.sizeGB = project, app, name, path, sizeGB
	return f.info, f.err
}

func (f *fakeService) List(project, app string) ([]client.VolumeInfo, error) {
	f.listCalled = true
	f.project, f.app = project, app
	return f.volumes, f.err
}

func (f *fakeService) Remove(project, app, name string, purge bool) error {
	f.removeCalled = true
	f.project, f.app, f.name, f.purge = project, app, name, purge
	return f.err
}

func execCommand(svc Service, args ...string) (string, error) {
	cmd := NewCommand(svc)
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestCommandAddPrintsCreatedAndWarning(t *testing.T) {
	svc := &fakeService{info: client.VolumeInfo{Name: "data", Path: "/var/lib/data", SizeGB: 5, Warning: "backup"}}
	out, err := execCommand(svc, "add", "web", "/var/lib/data", "--project", "proj", "--size", "5", "--name", "data")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.addCalled || svc.project != "proj" || svc.app != "web" || svc.name != "data" || svc.path != "/var/lib/data" || svc.sizeGB != 5 {
		t.Fatalf("call = add=%v %s/%s/%s/%s %d", svc.addCalled, svc.project, svc.app, svc.name, svc.path, svc.sizeGB)
	}
	want := "created data (5GB at /var/lib/data)\nbackup\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandAddOmitsEmptyWarning(t *testing.T) {
	svc := &fakeService{info: client.VolumeInfo{Name: "cache", Path: "/cache", SizeGB: 1}}
	out, err := execCommand(svc, "add", "web", "/cache", "--project", "proj", "--size", "1")
	if err != nil {
		t.Fatal(err)
	}
	if out != "created cache (1GB at /cache)\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandListPrintsTable(t *testing.T) {
	svc := &fakeService{volumes: []client.VolumeInfo{
		{Name: "data", Path: "/var/lib/data", SizeGB: 5},
		{Name: "cache", Path: "/var/cache", SizeGB: 1},
	}}
	out, err := execCommand(svc, "list", "web", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled || svc.project != "proj" || svc.app != "web" {
		t.Fatalf("call = list=%v %s/%s", svc.listCalled, svc.project, svc.app)
	}
	for _, want := range []string{"NAME", "PATH", "SIZE", "data", "/var/lib/data", "5GB", "cache", "/var/cache", "1GB"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandRemovePrintsPurgeState(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "remove", "web", "data", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.removeCalled || svc.project != "proj" || svc.app != "web" || svc.name != "data" || svc.purge {
		t.Fatalf("call = remove=%v %s/%s/%s purge=%v", svc.removeCalled, svc.project, svc.app, svc.name, svc.purge)
	}
	if out != "removed data (PVC and data kept in cluster)\n" {
		t.Fatalf("output = %q", out)
	}

	svc = &fakeService{}
	out, err = execCommand(svc, "remove", "web", "data", "--project", "proj", "--purge")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.removeCalled || !svc.purge {
		t.Fatalf("call = remove=%v purge=%v", svc.removeCalled, svc.purge)
	}
	if out != "removed data (data purged)\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandPropagatesServiceErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"add", "web", "/data", "--project", "proj", "--size", "5"},
		{"list", "web", "--project", "proj"},
		{"remove", "web", "data", "--project", "proj"},
	} {
		svc := &fakeService{err: wantErr}
		if _, err := execCommand(svc, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresProjectSizeAndArgs(t *testing.T) {
	for _, args := range [][]string{
		{"add", "web", "/data", "--project", "proj"},
		{"add", "web", "/data", "--size", "5"},
		{"add", "web", "--project", "proj", "--size", "5"},
		{"list", "web"},
		{"list", "web", "extra", "--project", "proj"},
		{"remove", "web", "data"},
		{"remove", "web", "--project", "proj"},
	} {
		svc := &fakeService{}
		if _, err := execCommand(svc, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
