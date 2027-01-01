package backup

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	info       client.BackupInfo
	rows       []client.BackupInfo
	removed    int
	report     Report
	err        error
	noUpload   bool
	created    bool
	listed     bool
	pruned     bool
	verified   bool
	verifyPath string
}

func (f *fakeService) Create(noUpload bool) (client.BackupInfo, error) {
	f.created = true
	f.noUpload = noUpload
	return f.info, f.err
}

func (f *fakeService) List() ([]client.BackupInfo, error) {
	f.listed = true
	return f.rows, f.err
}

func (f *fakeService) Prune() (int, error) {
	f.pruned = true
	return f.removed, f.err
}

func (f *fakeService) Verify(path string) (Report, error) {
	f.verified = true
	f.verifyPath = path
	return f.report, f.err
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

func TestCommandCreatePassesNoUploadAndPrintsWarnings(t *testing.T) {
	svc := &fakeService{info: client.BackupInfo{ID: 4, Path: "/b/1.tar.gz", SizeBytes: 99, Uploaded: false, Warnings: []string{"s3 off", "addon skipped"}}}
	out, err := execCommand(svc, "create", "--no-upload")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.created || !svc.noUpload {
		t.Fatalf("call = created=%v noUpload=%v", svc.created, svc.noUpload)
	}
	want := "backup 4: /b/1.tar.gz (99 bytes, uploaded: false)\nwarning: s3 off\nwarning: addon skipped\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandListPrintsTable(t *testing.T) {
	svc := &fakeService{rows: []client.BackupInfo{
		{ID: 1, Path: "a.tar.gz", SizeBytes: 10, Uploaded: true, CreatedAt: "2026-01-01"},
		{ID: 2, Path: "b.tar.gz", SizeBytes: 20, Uploaded: false, CreatedAt: "2026-01-02"},
	}}
	out, err := execCommand(svc, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listed {
		t.Fatal("List not called")
	}
	for _, want := range []string{"ID", "PATH", "SIZE", "UPLOADED", "CREATED", "a.tar.gz", "2026-01-02"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandPrunePrintsCount(t *testing.T) {
	svc := &fakeService{removed: 3}
	out, err := execCommand(svc, "prune")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.pruned || out != "removed 3 backup(s)\n" {
		t.Fatalf("pruned=%v output=%q", svc.pruned, out)
	}
}

func TestCommandVerifyPrintsReport(t *testing.T) {
	svc := &fakeService{report: Report{Files: []string{"luncur.db", "luncur.key"}, Tables: 12, Integrity: "ok", SealerKey: true}}
	out, err := execCommand(svc, "verify", "x.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.verified || svc.verifyPath != "x.tar.gz" {
		t.Fatalf("call = verified=%v path=%q", svc.verified, svc.verifyPath)
	}
	want := "ok: 2 files, 12 tables, integrity=ok, sealer key=true\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandPropagatesErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"create"},
		{"list"},
		{"prune"},
		{"verify", "x.tar.gz"},
	} {
		if _, err := execCommand(&fakeService{err: wantErr}, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresArgs(t *testing.T) {
	for _, args := range [][]string{
		{"create", "extra"},
		{"list", "extra"},
		{"prune", "extra"},
		{"verify"},
		{"verify", "a", "b"},
	} {
		if _, err := execCommand(&fakeService{}, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
