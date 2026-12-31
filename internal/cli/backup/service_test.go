package backup

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	info         client.BackupInfo
	rows         []client.BackupInfo
	removed      int
	err          error
	noUpload     bool
	createCalled bool
	listCalled   bool
	pruneCalled  bool
}

func (f *fakeClient) CreateBackup(noUpload bool) (client.BackupInfo, error) {
	f.createCalled = true
	f.noUpload = noUpload
	return f.info, f.err
}

func (f *fakeClient) ListBackups() ([]client.BackupInfo, error) {
	f.listCalled = true
	return f.rows, f.err
}

func (f *fakeClient) PruneBackups() (int, error) {
	f.pruneCalled = true
	return f.removed, f.err
}

func TestServiceCreateCallsClient(t *testing.T) {
	fc := &fakeClient{info: client.BackupInfo{ID: 9, Path: "x.tar.gz"}}
	svc := NewService(func() (Client, error) { return fc, nil }, nil)
	got, err := svc.Create(true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.info) || !fc.createCalled || !fc.noUpload {
		t.Fatalf("got=%+v called=%v noUpload=%v", got, fc.createCalled, fc.noUpload)
	}
}

func TestServiceListCallsClient(t *testing.T) {
	fc := &fakeClient{rows: []client.BackupInfo{{ID: 1}}}
	svc := NewService(func() (Client, error) { return fc, nil }, nil)
	got, err := svc.List()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.rows) || !fc.listCalled {
		t.Fatalf("got=%+v called=%v", got, fc.listCalled)
	}
}

func TestServicePruneCallsClient(t *testing.T) {
	fc := &fakeClient{removed: 2}
	svc := NewService(func() (Client, error) { return fc, nil }, nil)
	got, err := svc.Prune()
	if err != nil {
		t.Fatal(err)
	}
	if got != 2 || !fc.pruneCalled {
		t.Fatalf("got=%d called=%v", got, fc.pruneCalled)
	}
}

func TestServiceVerifyDoesNotNeedClient(t *testing.T) {
	want := Report{Files: []string{"luncur.db"}, Tables: 3, Integrity: "ok", SealerKey: true}
	var path string
	svc := NewService(func() (Client, error) { t.Fatal("client must not be requested"); return nil, nil }, func(p string) (Report, error) {
		path = p
		return want, nil
	})
	got, err := svc.Verify("a.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if path != "a.tar.gz" || !reflect.DeepEqual(got, want) {
		t.Fatalf("path=%q got=%+v", path, got)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr }, nil)
	if _, err := svc.Create(false); !errors.Is(err, wantErr) {
		t.Fatalf("create err = %v", err)
	}
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Prune(); !errors.Is(err, wantErr) {
		t.Fatalf("prune err = %v", err)
	}
	if fc.createCalled || fc.listCalled || fc.pruneCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil }, nil)
	if _, err := svc.Create(false); !errors.Is(err, wantErr) {
		t.Fatalf("create err = %v", err)
	}
	if _, err := svc.List(); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Prune(); !errors.Is(err, wantErr) {
		t.Fatalf("prune err = %v", err)
	}
}
