package sshkey

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	path, name   string
	resolvedName string
	fp           string
	keys         []client.SSHKeyInfo
	removedID    int64
	listCalled   bool
	removeCalled bool
	addErr       error
	listErr      error
	removeErr    error
}

func (f *fakeService) Add(path, name string) (string, string, error) {
	f.path, f.name = path, name
	return f.resolvedName, f.fp, f.addErr
}

func (f *fakeService) List() ([]client.SSHKeyInfo, error) {
	f.listCalled = true
	return f.keys, f.listErr
}

func (f *fakeService) Remove(id int64) error {
	f.removeCalled = true
	f.removedID = id
	return f.removeErr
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

func TestCommandAddPassesPathAndName(t *testing.T) {
	svc := &fakeService{resolvedName: "laptop", fp: "SHA256:abc"}
	out, err := execCommand(svc, "add", "C:/keys/id.pub", "--name", "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if svc.path != "C:/keys/id.pub" || svc.name != "laptop" {
		t.Fatalf("got path=%q name=%q", svc.path, svc.name)
	}
	if out != "added laptop (SHA256:abc)\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandAddDefaultsPathEmpty(t *testing.T) {
	svc := &fakeService{resolvedName: "key", fp: "fp"}
	out, err := execCommand(svc, "add")
	if err != nil {
		t.Fatal(err)
	}
	if svc.path != "" || svc.name != "" {
		t.Fatalf("got path=%q name=%q", svc.path, svc.name)
	}
	if out != "added key (fp)\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandListPrintsTable(t *testing.T) {
	svc := &fakeService{keys: []client.SSHKeyInfo{
		{ID: 1, Name: "laptop", Fingerprint: "fp1", CreatedAt: "today"},
	}}
	out, err := execCommand(svc, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled {
		t.Fatal("list not called")
	}
	for _, want := range []string{"ID", "NAME", "FINGERPRINT", "ADDED", "1", "laptop", "fp1", "today"} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in output %q", want, out)
		}
	}
}

func TestCommandRemoveParsesID(t *testing.T) {
	svc := &fakeService{}
	if _, err := execCommand(svc, "remove", "42"); err != nil {
		t.Fatal(err)
	}
	if !svc.removeCalled || svc.removedID != 42 {
		t.Fatalf("called=%v id=%d", svc.removeCalled, svc.removedID)
	}
	if _, err := execCommand(svc, "remove", "nope"); err == nil || err.Error() != `invalid id "nope"` {
		t.Fatalf("err = %v", err)
	}
	if _, err := execCommand(svc, "remove"); err == nil {
		t.Fatal("missing id should fail")
	}
	if _, err := execCommand(svc, "add", "a", "b"); err == nil {
		t.Fatal("too many args should fail")
	}
}

func TestCommandPropagatesErrors(t *testing.T) {
	addErr := errors.New("add failed")
	if _, err := execCommand(&fakeService{addErr: addErr}, "add"); !errors.Is(err, addErr) {
		t.Fatalf("add err = %v", err)
	}
	listErr := errors.New("list failed")
	if _, err := execCommand(&fakeService{listErr: listErr}, "list"); !errors.Is(err, listErr) {
		t.Fatalf("list err = %v", err)
	}
	removeErr := errors.New("remove failed")
	if _, err := execCommand(&fakeService{removeErr: removeErr}, "remove", "1"); !errors.Is(err, removeErr) {
		t.Fatalf("remove err = %v", err)
	}
}
