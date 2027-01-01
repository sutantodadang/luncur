package env

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

type fakeService struct {
	project, app, key, value, dotenv string
	env                              map[string]string
	count                            int
	err                              error
	called                           string
}

func (f *fakeService) Set(project, app, key, value string) error {
	f.called = "set"
	f.project, f.app, f.key, f.value = project, app, key, value
	return f.err
}

func (f *fakeService) Unset(project, app, key string) error {
	f.called = "unset"
	f.project, f.app, f.key = project, app, key
	return f.err
}

func (f *fakeService) List(project, app string) (map[string]string, error) {
	f.called = "list"
	f.project, f.app = project, app
	return f.env, f.err
}

func (f *fakeService) Push(project, app, dotenv string) (int, error) {
	f.called = "push"
	f.project, f.app, f.dotenv = project, app, dotenv
	return f.count, f.err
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

func TestCommandSetPrintsKeyNotValue(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "set", "web", "K=v=w", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if svc.called != "set" || svc.project != "proj" || svc.app != "web" || svc.key != "K" || svc.value != "v=w" {
		t.Fatalf("call = %+v", svc)
	}
	if out != "set K on web\n" || strings.Contains(out, "v=") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandSetRejectsBadPairBeforeService(t *testing.T) {
	for _, pair := range []string{"NOEQUALS", "=value"} {
		svc := &fakeService{}
		if _, err := execCommand(svc, "set", "web", pair, "--project", "proj"); err == nil {
			t.Fatalf("%q: expected error", pair)
		}
		if svc.called != "" {
			t.Fatalf("%q: service must not be called", pair)
		}
	}
}

func TestCommandUnset(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "unset", "web", "K", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if svc.called != "unset" || svc.project != "proj" || svc.app != "web" || svc.key != "K" {
		t.Fatalf("call = %+v", svc)
	}
	if out != "unset K on web\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandListSorted(t *testing.T) {
	svc := &fakeService{env: map[string]string{"Z": "1", "A": "2", "M": "3"}}
	out, err := execCommand(svc, "list", "web", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if svc.called != "list" || svc.project != "proj" || svc.app != "web" {
		t.Fatalf("call = %+v", svc)
	}
	if out != "A=2\nM=3\nZ=1\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandPushFromStdin(t *testing.T) {
	svc := &fakeService{count: 2}
	cmd := NewCommand(svc)
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetIn(strings.NewReader("A=1\nB=2\n"))
	cmd.SetArgs([]string{"push", "web", "-", "--project", "proj"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if svc.called != "push" || svc.project != "proj" || svc.app != "web" || svc.dotenv != "A=1\nB=2\n" {
		t.Fatalf("call = %+v", svc)
	}
	if out.String() != "set 2 vars on web\n" {
		t.Fatalf("output = %q", out.String())
	}
}

func TestCommandPushMissingFileSkipsService(t *testing.T) {
	svc := &fakeService{}
	if _, err := execCommand(svc, "push", "web", t.TempDir()+"/missing.env", "--project", "proj"); err == nil {
		t.Fatal("expected error")
	}
	if svc.called != "" {
		t.Fatal("service must not be called when the file cannot be read")
	}
}

func TestCommandPropagatesServiceErrors(t *testing.T) {
	wantErr := errors.New("api down")
	dotenv := t.TempDir() + "/app.env"
	if err := os.WriteFile(dotenv, []byte("K=v\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"set", "web", "K=v", "--project", "proj"},
		{"unset", "web", "K", "--project", "proj"},
		{"list", "web", "--project", "proj"},
		{"push", "web", dotenv, "--project", "proj"},
	} {
		svc := &fakeService{err: wantErr}
		if _, err := execCommand(svc, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresProjectAndArgs(t *testing.T) {
	for _, args := range [][]string{
		{"set", "web", "K=v"},
		{"set", "web", "--project", "proj"},
		{"unset", "web", "K"},
		{"unset", "web", "--project", "proj"},
		{"list", "web"},
		{"list", "--project", "proj"},
		{"push", "web", "-"},
		{"push", "web", "--project", "proj"},
	} {
		svc := &fakeService{}
		if _, err := execCommand(svc, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
		if svc.called != "" {
			t.Fatalf("%v: service must not be called", args)
		}
	}
}
