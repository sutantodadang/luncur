package preview

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	project, branch, from, name string
	previews                    []client.PreviewInfo
	info                        client.PreviewInfo
	err                         error
	listCalled                  bool
	createCalled                bool
	removeCalled                bool
}

func (f *fakeService) List(project string) ([]client.PreviewInfo, error) {
	f.listCalled = true
	f.project = project
	return f.previews, f.err
}

func (f *fakeService) Create(project, branch, from string) (client.PreviewInfo, error) {
	f.createCalled = true
	f.project, f.branch, f.from = project, branch, from
	return f.info, f.err
}

func (f *fakeService) Remove(project, name string) error {
	f.removeCalled = true
	f.project, f.name = project, name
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
	svc := &fakeService{previews: []client.PreviewInfo{{
		Name:         "feature-x",
		SourceBranch: "feature/x",
		LastActiveAt: "2026-07-01",
		Apps: []client.PreviewApp{
			{Name: "web", URL: "https://web.preview"},
			{Name: "api", URL: "https://api.preview"},
		},
	}}}
	out, err := execCommand(svc, "ls", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled || svc.project != "proj" {
		t.Fatalf("call = list=%v project=%q", svc.listCalled, svc.project)
	}
	for _, want := range []string{"NAME", "BRANCH", "LAST-ACTIVE", "APPS", "feature-x", "feature/x", "2026-07-01", "web=https://web.preview", "api=https://api.preview"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandCreatePrintsResult(t *testing.T) {
	svc := &fakeService{info: client.PreviewInfo{Name: "feature-x", SourceBranch: "feature/x"}}
	out, err := execCommand(svc, "create", "feature/x", "--project", "proj", "--from", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.createCalled || svc.project != "proj" || svc.branch != "feature/x" || svc.from != "staging" {
		t.Fatalf("call = create=%v %q/%q/%q", svc.createCalled, svc.project, svc.branch, svc.from)
	}
	if out != "created preview feature-x (branch feature/x)\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandRemovePrintsResult(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "rm", "feature-x", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.removeCalled || svc.project != "proj" || svc.name != "feature-x" {
		t.Fatalf("call = remove=%v %q/%q", svc.removeCalled, svc.project, svc.name)
	}
	if out != "removed feature-x\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandPropagatesErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"ls", "--project", "proj"},
		{"create", "feature/x", "--project", "proj"},
		{"rm", "feature-x", "--project", "proj"},
	} {
		if _, err := execCommand(&fakeService{err: wantErr}, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresProjectAndArgs(t *testing.T) {
	for _, args := range [][]string{
		{"ls"},
		{"ls", "extra", "--project", "proj"},
		{"create", "branch"},
		{"create"},
		{"create", "a", "b", "--project", "proj"},
		{"rm"},
		{"rm", "a", "b", "--project", "proj"},
	} {
		svc := &fakeService{}
		if _, err := execCommand(svc, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
