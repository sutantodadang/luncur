package sshkey

import (
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	addedName string
	addedKey  string
	fp        string
	keys      []client.SSHKeyInfo
	removedID int64
	calls     []string
	err       error
}

func (f *fakeClient) AddSSHKey(name, publicKey string) (string, error) {
	f.calls = append(f.calls, "add")
	f.addedName, f.addedKey = name, publicKey
	return f.fp, f.err
}

func (f *fakeClient) ListSSHKeys() ([]client.SSHKeyInfo, error) {
	f.calls = append(f.calls, "list")
	return f.keys, f.err
}

func (f *fakeClient) DeleteSSHKey(id int64) error {
	f.calls = append(f.calls, "remove")
	f.removedID = id
	return f.err
}

func newTestService(fc *fakeClient, clientErr error, key []byte) Service {
	return NewService(
		func() (Client, error) {
			if clientErr != nil {
				return nil, clientErr
			}
			return fc, nil
		},
		func() (string, error) { return "C:/keys/default.pub", nil },
		func(path string) ([]byte, error) {
			if path != "C:/keys/default.pub" && path != "C:/keys/explicit.pub" {
				return nil, errors.New("unexpected path " + path)
			}
			return key, nil
		},
		func() (string, error) { return "laptop", nil },
	)
}

func TestServiceAddResolvesPathAndName(t *testing.T) {
	fc := &fakeClient{fp: "SHA256:abc"}
	svc := newTestService(fc, nil, []byte("ssh-ed25519 AAAA"))
	name, fp, err := svc.Add("", "")
	if err != nil {
		t.Fatal(err)
	}
	if name != "laptop" || fp != "SHA256:abc" {
		t.Fatalf("got name=%q fp=%q", name, fp)
	}
	if fc.addedName != "laptop" || fc.addedKey != "ssh-ed25519 AAAA" {
		t.Fatalf("client got name=%q key=%q", fc.addedName, fc.addedKey)
	}
}

func TestServiceAddUsesExplicitPathAndName(t *testing.T) {
	fc := &fakeClient{fp: "SHA256:abc"}
	hostnameCalled := false
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { t.Fatal("resolve path should not be called"); return "", nil },
		func(path string) ([]byte, error) {
			if path != "C:/keys/explicit.pub" {
				t.Fatalf("path = %q", path)
			}
			return []byte("key"), nil
		},
		func() (string, error) { hostnameCalled = true; return "host", nil },
	)
	name, _, err := svc.Add("C:/keys/explicit.pub", "work")
	if err != nil {
		t.Fatal(err)
	}
	if name != "work" || fc.addedName != "work" {
		t.Fatalf("name = %q, client = %q", name, fc.addedName)
	}
	if hostnameCalled {
		t.Fatal("hostname must not be called when name is explicit")
	}
}

func TestServiceAddFallsBackToKeyOnHostnameError(t *testing.T) {
	fc := &fakeClient{fp: "fp"}
	svc := NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "p", nil },
		func(string) ([]byte, error) { return []byte("k"), nil },
		func() (string, error) { return "", errors.New("no hostname") },
	)
	name, _, err := svc.Add("", "")
	if err != nil {
		t.Fatal(err)
	}
	if name != "key" || fc.addedName != "key" {
		t.Fatalf("got name=%q client=%q", name, fc.addedName)
	}
}

func TestServiceAddPropagatesErrorsInOrder(t *testing.T) {
	clientErr := errors.New("not logged in")
	pathCalled := false
	fc := &fakeClient{}
	svc := NewService(
		func() (Client, error) { return nil, clientErr },
		func() (string, error) { pathCalled = true; return "", nil },
		func(string) ([]byte, error) { return nil, nil },
		func() (string, error) { return "", nil },
	)
	if _, _, err := svc.Add("", ""); !errors.Is(err, clientErr) {
		t.Fatalf("err = %v", err)
	}
	if pathCalled {
		t.Fatal("path must not resolve without a client")
	}

	pathErr := errors.New("no public key")
	svc = NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "", pathErr },
		func(string) ([]byte, error) { t.Fatal("read should not be called"); return nil, nil },
		func() (string, error) { return "", nil },
	)
	if _, _, err := svc.Add("", ""); !errors.Is(err, pathErr) {
		t.Fatalf("err = %v", err)
	}

	readErr := errors.New("read failed")
	svc = NewService(
		func() (Client, error) { return fc, nil },
		func() (string, error) { return "p", nil },
		func(string) ([]byte, error) { return nil, readErr },
		func() (string, error) { t.Fatal("hostname should not be called"); return "", nil },
	)
	if _, _, err := svc.Add("", ""); !errors.Is(err, readErr) {
		t.Fatalf("err = %v", err)
	}

	apiErr := errors.New("api down")
	fc.err = apiErr
	svc = newTestService(fc, nil, []byte("k"))
	if _, _, err := svc.Add("", "work"); !errors.Is(err, apiErr) {
		t.Fatalf("err = %v", err)
	}
}

func TestServiceListAndRemove(t *testing.T) {
	fc := &fakeClient{keys: []client.SSHKeyInfo{{ID: 7, Name: "laptop"}}}
	svc := newTestService(fc, nil, nil)
	keys, err := svc.List()
	if err != nil || len(keys) != 1 || keys[0].ID != 7 {
		t.Fatalf("keys=%+v err=%v", keys, err)
	}
	if err := svc.Remove(7); err != nil {
		t.Fatal(err)
	}
	if fc.removedID != 7 {
		t.Fatalf("removed id = %d", fc.removedID)
	}
	if len(fc.calls) != 2 || fc.calls[0] != "list" || fc.calls[1] != "remove" {
		t.Fatalf("calls = %v", fc.calls)
	}
}

func TestServiceClientErrorStopsAPI(t *testing.T) {
	wantErr := errors.New("no config")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr }, nil, nil, nil)
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.Remove(1); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
	if len(fc.calls) != 0 {
		t.Fatalf("calls = %v", fc.calls)
	}
}
