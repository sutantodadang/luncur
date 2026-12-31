package token

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	tokens     []client.TokenInfo
	err        error
	listCalled bool
	revoked    bool
	id         int64
}

func (f *fakeService) List() ([]client.TokenInfo, error) {
	f.listCalled = true
	return f.tokens, f.err
}

func (f *fakeService) Revoke(id int64) error {
	f.revoked = true
	f.id = id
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

func TestCommandListPrintsTable(t *testing.T) {
	svc := &fakeService{tokens: []client.TokenInfo{
		{ID: 7, Name: "ci", CreatedAt: "2026-01-01", LastUsedAt: "2026-02-01", ExpiresAt: "never"},
	}}
	out, err := execCommand(svc, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled {
		t.Fatal("List not called")
	}
	for _, want := range []string{"ID", "NAME", "CREATED", "LAST USED", "EXPIRES", "7", "ci", "2026-01-01", "2026-02-01", "never"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandRevokeParsesID(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "revoke", "42")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.revoked || svc.id != 42 {
		t.Fatalf("call = revoked=%v id=%d", svc.revoked, svc.id)
	}
	if out != "" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandRevokeRejectsBadID(t *testing.T) {
	svc := &fakeService{}
	if _, err := execCommand(svc, "revoke", "abc"); err == nil || !strings.Contains(err.Error(), `invalid id "abc"`) {
		t.Fatalf("err = %v", err)
	}
	if svc.revoked {
		t.Fatal("Revoke must not be called for bad id")
	}
}

func TestCommandPropagatesErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"list"},
		{"revoke", "1"},
	} {
		if _, err := execCommand(&fakeService{err: wantErr}, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresArgs(t *testing.T) {
	for _, args := range [][]string{
		{"list", "extra"},
		{"revoke"},
		{"revoke", "1", "2"},
	} {
		if _, err := execCommand(&fakeService{}, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
