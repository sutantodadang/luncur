package doctor

import (
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	serverVersion string
	checks        []client.DoctorCheck
	err           error
	called        bool
}

func (f *fakeClient) Doctor() (string, []client.DoctorCheck, error) {
	f.called = true
	return f.serverVersion, f.checks, f.err
}

func TestServiceAppendsVersionCheck(t *testing.T) {
	c := &fakeClient{
		serverVersion: "v1.2.3",
		checks:        []client.DoctorCheck{{Name: "database", Status: "ok", Detail: "reachable"}},
	}
	svc := NewService(func() (Client, error) { return c, nil }, "v1.2.3")
	checks, err := svc.Diagnose()
	if err != nil {
		t.Fatal(err)
	}
	if !c.called {
		t.Fatal("client not called")
	}
	if len(checks) != 2 || checks[0].Name != "database" {
		t.Fatalf("checks = %+v", checks)
	}
	if checks[1] != (client.DoctorCheck{Name: "version", Status: "ok", Detail: "client v1.2.3 == server v1.2.3"}) {
		t.Fatalf("version check = %+v", checks[1])
	}
}

func TestServiceVersionMismatchIsWarn(t *testing.T) {
	c := &fakeClient{serverVersion: "v9.9.9"}
	svc := NewService(func() (Client, error) { return c, nil }, "dev")
	checks, err := svc.Diagnose()
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].Status != "warn" ||
		checks[0].Detail != "client dev != server v9.9.9" {
		t.Fatalf("checks = %+v", checks)
	}
}

func TestServiceErrors(t *testing.T) {
	wantErr := errors.New("boom")
	factoryErr := NewService(func() (Client, error) { return nil, wantErr }, "dev")
	if checks, err := factoryErr.Diagnose(); !errors.Is(err, wantErr) || checks != nil {
		t.Fatalf("factory error: checks=%+v err=%v", checks, err)
	}
	clientErr := NewService(func() (Client, error) { return &fakeClient{err: wantErr}, nil }, "dev")
	if checks, err := clientErr.Diagnose(); !errors.Is(err, wantErr) || checks != nil {
		t.Fatalf("client error: checks=%+v err=%v", checks, err)
	}
}
