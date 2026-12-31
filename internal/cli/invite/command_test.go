package invite

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	info         client.InviteInfo
	server       string
	invites      []client.InviteInfo
	err          error
	role, email  string
	listCalled   bool
	revokeToken  string
	created      bool
	revokeCalled bool
}

func (f *fakeService) Create(role, email string) (client.InviteInfo, string, error) {
	f.created = true
	f.role, f.email = role, email
	return f.info, f.server, f.err
}

func (f *fakeService) List() ([]client.InviteInfo, error) {
	f.listCalled = true
	return f.invites, f.err
}

func (f *fakeService) Revoke(token string) error {
	f.revokeCalled = true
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

func TestCommandCreatePrintsInviteAndDefaults(t *testing.T) {
	svc := &fakeService{
		info:   client.InviteInfo{Role: "member", ExpiresAt: "2026-07-05T00:00:00Z", Path: "/invite/abc", Emailed: true},
		server: "https://luncur.example",
	}
	out, err := execCommand(svc, "create")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.created || svc.role != "member" || svc.email != "" {
		t.Fatalf("call = %v %q %q", svc.created, svc.role, svc.email)
	}
	want := "invite created (role member, expires 2026-07-05T00:00:00Z):\nhttps://luncur.example/invite/abc\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandCreateEmailed(t *testing.T) {
	svc := &fakeService{
		info:   client.InviteInfo{Role: "admin", ExpiresAt: "t", Path: "/p", Emailed: true},
		server: "https://luncur.example",
	}
	out, err := execCommand(svc, "create", "--role", "admin", "--email", "a@b.test")
	if err != nil {
		t.Fatal(err)
	}
	if svc.role != "admin" || svc.email != "a@b.test" {
		t.Fatalf("call = %q %q", svc.role, svc.email)
	}
	if !strings.Contains(out, "invite created (role admin, expires t):\nhttps://luncur.example/p\n") {
		t.Fatalf("output = %q", out)
	}
	if !strings.HasSuffix(out, "emailed to a@b.test\n") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandCreateEmailWarning(t *testing.T) {
	svc := &fakeService{
		info:   client.InviteInfo{Role: "member", ExpiresAt: "t", Path: "/p", Warning: "smtp off"},
		server: "https://luncur.example",
	}
	out, err := execCommand(svc, "create", "--email", "a@b.test")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "warning: smtp off\n") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandList(t *testing.T) {
	svc := &fakeService{invites: []client.InviteInfo{
		{Token: "tok1", Role: "member", ExpiresAt: "t1", Used: false},
		{Token: "tok2", Role: "admin", ExpiresAt: "t2", Used: true},
	}}
	out, err := execCommand(svc, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled {
		t.Fatal("list not called")
	}
	for _, want := range []string{"TOKEN", "ROLE", "EXPIRES", "USED", "tok1", "tok2", "true"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandRevoke(t *testing.T) {
	svc := &fakeService{}
	if _, err := execCommand(svc, "revoke", "tok1"); err != nil {
		t.Fatal(err)
	}
	if !svc.revokeCalled {
		t.Fatal("revoke not called")
	}
}

func TestCommandRequiresRevokeToken(t *testing.T) {
	if _, err := execCommand(&fakeService{}, "revoke"); err == nil {
		t.Fatal("expected error")
	}
}

func TestCommandPropagatesErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"create"},
		{"list"},
		{"revoke", "tok1"},
	} {
		if _, err := execCommand(&fakeService{err: wantErr}, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}
