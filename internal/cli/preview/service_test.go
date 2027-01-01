package preview

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	project, branch, from, name string
	previews                    []client.PreviewInfo
	info                        client.PreviewInfo
	err                         error
	listCalled                  bool
	createCalled                bool
	deleteCalled                bool
}

func (f *fakeClient) ListPreviews(project string) ([]client.PreviewInfo, error) {
	f.listCalled = true
	f.project = project
	return f.previews, f.err
}

func (f *fakeClient) CreatePreview(project, branch, from string) (client.PreviewInfo, error) {
	f.createCalled = true
	f.project, f.branch, f.from = project, branch, from
	return f.info, f.err
}

func (f *fakeClient) DeletePreview(project, name string) error {
	f.deleteCalled = true
	f.project, f.name = project, name
	return f.err
}

func TestServiceListCallsClient(t *testing.T) {
	fc := &fakeClient{previews: []client.PreviewInfo{{Name: "feature-x"}}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List("proj")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.previews) {
		t.Fatalf("previews = %+v", got)
	}
	if !fc.listCalled || fc.project != "proj" {
		t.Fatalf("call = list=%v project=%q", fc.listCalled, fc.project)
	}
}

func TestServiceCreateCallsClient(t *testing.T) {
	fc := &fakeClient{info: client.PreviewInfo{Name: "feature-x", SourceBranch: "feature/x"}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Create("proj", "feature/x", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.info) {
		t.Fatalf("info = %+v", got)
	}
	if !fc.createCalled || fc.project != "proj" || fc.branch != "feature/x" || fc.from != "staging" {
		t.Fatalf("call = create=%v %q/%q/%q", fc.createCalled, fc.project, fc.branch, fc.from)
	}
}

func TestServiceRemoveCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.Remove("proj", "feature-x"); err != nil {
		t.Fatal(err)
	}
	if !fc.deleteCalled || fc.project != "proj" || fc.name != "feature-x" {
		t.Fatalf("call = delete=%v %q/%q", fc.deleteCalled, fc.project, fc.name)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.List("proj"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Create("proj", "b", ""); !errors.Is(err, wantErr) {
		t.Fatalf("create err = %v", err)
	}
	if err := svc.Remove("proj", "p"); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
	if fc.listCalled || fc.createCalled || fc.deleteCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.List("proj"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Create("proj", "b", ""); !errors.Is(err, wantErr) {
		t.Fatalf("create err = %v", err)
	}
	if err := svc.Remove("proj", "p"); !errors.Is(err, wantErr) {
		t.Fatalf("remove err = %v", err)
	}
}
