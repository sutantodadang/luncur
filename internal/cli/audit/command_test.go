package audit

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	entries  []client.AuditEntry
	err      error
	called   bool
	limit    int
	offset   int
	user     string
	contains string
}

func (f *fakeService) List(limit, offset int, user, contains string) ([]client.AuditEntry, error) {
	f.called = true
	f.limit, f.offset, f.user, f.contains = limit, offset, user, contains
	return f.entries, f.err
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
	svc := &fakeService{entries: []client.AuditEntry{
		{ID: 7, CreatedAt: "2026-01-01", UserEmail: "root@b.co", Action: "POST /v1/projects", Target: "proj"},
	}}
	out, err := execCommand(svc)
	if err != nil {
		t.Fatal(err)
	}
	if !svc.called {
		t.Fatal("List not called")
	}
	for _, want := range []string{"ID", "TIME", "USER", "ACTION", "TARGET", "7", "2026-01-01", "root@b.co", "POST /v1/projects", "proj"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandPassesFlags(t *testing.T) {
	svc := &fakeService{}
	if _, err := execCommand(svc, "--limit", "5", "--offset", "2", "--user", "a@b.co", "--contains", "POST"); err != nil {
		t.Fatal(err)
	}
	if !svc.called || svc.limit != 5 || svc.offset != 2 || svc.user != "a@b.co" || svc.contains != "POST" {
		t.Fatalf("call = called=%v limit=%d offset=%d user=%q contains=%q", svc.called, svc.limit, svc.offset, svc.user, svc.contains)
	}
}

func TestCommandDefaults(t *testing.T) {
	svc := &fakeService{}
	if _, err := execCommand(svc); err != nil {
		t.Fatal(err)
	}
	if svc.limit != 50 || svc.offset != 0 || svc.user != "" || svc.contains != "" {
		t.Fatalf("defaults = limit=%d offset=%d user=%q contains=%q", svc.limit, svc.offset, svc.user, svc.contains)
	}
}

func TestCommandPropagatesError(t *testing.T) {
	wantErr := errors.New("api down")
	if _, err := execCommand(&fakeService{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestCommandRejectsArgs(t *testing.T) {
	if _, err := execCommand(&fakeService{}, "extra"); err == nil {
		t.Fatal("expected error")
	}
}
