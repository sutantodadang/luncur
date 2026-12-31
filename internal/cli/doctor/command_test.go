package doctor

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	checks []client.DoctorCheck
	err    error
	called bool
}

func (f *fakeService) Diagnose() ([]client.DoctorCheck, error) {
	f.called = true
	return f.checks, f.err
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

func TestCommandPrintsTable(t *testing.T) {
	svc := &fakeService{checks: []client.DoctorCheck{
		{Name: "database", Status: "ok", Detail: "reachable"},
		{Name: "version", Status: "ok", Detail: "client dev == server dev"},
	}}
	out, err := execCommand(svc)
	if err != nil {
		t.Fatal(err)
	}
	if !svc.called {
		t.Fatal("service not called")
	}
	for _, want := range []string{"CHECK", "STATUS", "DETAIL", "database", "reachable", "version"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandFailPrintsThenErrors(t *testing.T) {
	svc := &fakeService{checks: []client.DoctorCheck{
		{Name: "kubernetes", Status: "fail", Detail: "not configured"},
	}}
	out, err := execCommand(svc)
	if err == nil || err.Error() != "doctor found failing checks" {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out, "kubernetes") {
		t.Fatalf("failing check not printed: %q", out)
	}
}

func TestCommandWarnOnlySucceeds(t *testing.T) {
	svc := &fakeService{checks: []client.DoctorCheck{
		{Name: "smtp", Status: "warn", Detail: "not configured"},
	}}
	out, err := execCommand(svc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "warn") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandPropagatesError(t *testing.T) {
	wantErr := errors.New("api down")
	out, err := execCommand(&fakeService{err: wantErr})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if strings.Contains(out, "CHECK") {
		t.Fatalf("table printed on error: %q", out)
	}
}

func TestCommandRejectsArgs(t *testing.T) {
	if _, err := execCommand(&fakeService{}, "extra"); err == nil {
		t.Fatal("expected error for unexpected arg")
	}
}
