package domain

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	project, env, app, hostname string
	info                        client.DomainInfo
	domains                     []client.DomainInfo
	err                         error
	addCalled                   bool
	listCalled                  bool
	removeCalled                bool
	retryCalled                 bool
}

func (f *fakeService) Add(project, env, app, hostname string) (client.DomainInfo, error) {
	f.addCalled = true
	f.project, f.env, f.app, f.hostname = project, env, app, hostname
	return f.info, f.err
}

func (f *fakeService) List(project, env, app string) ([]client.DomainInfo, error) {
	f.listCalled = true
	f.project, f.env, f.app = project, env, app
	return f.domains, f.err
}

func (f *fakeService) Remove(project, env, app, hostname string) error {
	f.removeCalled = true
	f.project, f.env, f.app, f.hostname = project, env, app, hostname
	return f.err
}

func (f *fakeService) Retry(project, env, app, hostname string) error {
	f.retryCalled = true
	f.project, f.env, f.app, f.hostname = project, env, app, hostname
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

func TestCommandAddPrintsHostnameAndWarning(t *testing.T) {
	svc := &fakeService{info: client.DomainInfo{Hostname: "www.example.com", DNSWarning: "point DNS at 1.2.3.4"}}
	out, err := execCommand(svc, "add", "web", "www.example.com", "--project", "proj", "--env", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.addCalled || svc.project != "proj" || svc.env != "prod" || svc.app != "web" || svc.hostname != "www.example.com" {
		t.Fatalf("call = add=%v %s/%s/%s/%s", svc.addCalled, svc.project, svc.env, svc.app, svc.hostname)
	}
	want := "added www.example.com\npoint DNS at 1.2.3.4\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandAddOmitsEmptyWarning(t *testing.T) {
	svc := &fakeService{info: client.DomainInfo{Hostname: "www.example.com"}}
	out, err := execCommand(svc, "add", "web", "www.example.com", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if out != "added www.example.com\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandListPrintsTable(t *testing.T) {
	svc := &fakeService{domains: []client.DomainInfo{
		{Hostname: "www.example.com", CertStatus: "issued", CertExpiresAt: "2027-01-01", CertError: ""},
		{Hostname: "api.example.com", CertStatus: "error", CertExpiresAt: "", CertError: "dns not ready"},
	}}
	out, err := execCommand(svc, "list", "web", "--project", "proj", "--env", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled || svc.project != "proj" || svc.env != "prod" || svc.app != "web" {
		t.Fatalf("call = list=%v %s/%s/%s", svc.listCalled, svc.project, svc.env, svc.app)
	}
	for _, want := range []string{"HOSTNAME", "CERT", "EXPIRES", "ERROR", "www.example.com", "issued", "2027-01-01", "api.example.com", "dns not ready"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandRemoveAndRetry(t *testing.T) {
	svc := &fakeService{}
	if out, err := execCommand(svc, "remove", "web", "www.example.com", "--project", "proj", "--env", "prod"); err != nil {
		t.Fatal(err)
	} else if out != "" {
		t.Fatalf("remove output = %q", out)
	}
	if !svc.removeCalled || svc.project != "proj" || svc.env != "prod" || svc.app != "web" || svc.hostname != "www.example.com" {
		t.Fatalf("remove call = %v %s/%s/%s/%s", svc.removeCalled, svc.project, svc.env, svc.app, svc.hostname)
	}

	svc = &fakeService{}
	if out, err := execCommand(svc, "retry", "web", "www.example.com", "--project", "proj", "--env", "prod"); err != nil {
		t.Fatal(err)
	} else if out != "" {
		t.Fatalf("retry output = %q", out)
	}
	if !svc.retryCalled || svc.project != "proj" || svc.env != "prod" || svc.app != "web" || svc.hostname != "www.example.com" {
		t.Fatalf("retry call = %v %s/%s/%s/%s", svc.retryCalled, svc.project, svc.env, svc.app, svc.hostname)
	}
}

func TestCommandPropagatesServiceErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"add", "web", "www.example.com", "--project", "proj"},
		{"list", "web", "--project", "proj"},
		{"remove", "web", "www.example.com", "--project", "proj"},
		{"retry", "web", "www.example.com", "--project", "proj"},
	} {
		svc := &fakeService{err: wantErr}
		if _, err := execCommand(svc, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresProjectAndArgs(t *testing.T) {
	for _, args := range [][]string{
		{"add", "web", "www.example.com"},
		{"list", "web"},
		{"remove", "web", "www.example.com"},
		{"retry", "web", "www.example.com"},
		{"add", "web", "--project", "proj"},
		{"list", "web", "extra", "--project", "proj"},
	} {
		svc := &fakeService{}
		if _, err := execCommand(svc, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
