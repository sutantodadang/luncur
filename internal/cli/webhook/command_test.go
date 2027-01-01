package webhook

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	project, app string
	info         client.WebhookInfo
	server       string
	err          error
	enabled      bool
	shown        bool
	disabled     bool
}

func (f *fakeService) Enable(project, app string) (client.WebhookInfo, string, error) {
	f.enabled = true
	f.project, f.app = project, app
	return f.info, f.server, f.err
}

func (f *fakeService) Show(project, app string) (client.WebhookInfo, string, error) {
	f.shown = true
	f.project, f.app = project, app
	return f.info, f.server, f.err
}

func (f *fakeService) Disable(project, app string) error {
	f.disabled = true
	f.project, f.app = project, app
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

func TestCommandEnablePrintsURLSecretAndHints(t *testing.T) {
	svc := &fakeService{
		info:   client.WebhookInfo{Path: "/hooks/apps/proj/g", Secret: "s3cret"},
		server: "https://luncur.example",
	}
	out, err := execCommand(svc, "enable", "g", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.enabled || svc.project != "proj" || svc.app != "g" {
		t.Fatalf("call = enabled=%v %s/%s", svc.enabled, svc.project, svc.app)
	}
	for _, want := range []string{
		"webhook URL: https://luncur.example/hooks/apps/proj/g\n",
		"secret: s3cret\n",
		"shown once — store it now\n",
		"GitHub/Gitea: paste the secret into the webhook's \"Secret\" field (HMAC)\n",
		"GitLab: paste the secret into the webhook's \"Secret token\" field\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

func TestCommandShowDisabled(t *testing.T) {
	svc := &fakeService{info: client.WebhookInfo{Enabled: false}}
	out, err := execCommand(svc, "show", "g", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.shown || svc.project != "proj" || svc.app != "g" {
		t.Fatalf("call = shown=%v %s/%s", svc.shown, svc.project, svc.app)
	}
	if out != "webhook: disabled\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandShowEnabledMasksSecret(t *testing.T) {
	svc := &fakeService{
		info:   client.WebhookInfo{Enabled: true, Path: "/hooks/apps/proj/g"},
		server: "https://luncur.example",
	}
	out, err := execCommand(svc, "show", "g", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	want := "webhook: enabled\nURL: https://luncur.example/hooks/apps/proj/g\nsecret: (set)\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandDisable(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "disable", "g", "--project", "proj")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.disabled || svc.project != "proj" || svc.app != "g" {
		t.Fatalf("call = disabled=%v %s/%s", svc.disabled, svc.project, svc.app)
	}
	if out != "webhook: disabled\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandPropagatesServiceErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"enable", "g", "--project", "proj"},
		{"show", "g", "--project", "proj"},
		{"disable", "g", "--project", "proj"},
	} {
		svc := &fakeService{err: wantErr}
		if _, err := execCommand(svc, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresProjectAndApp(t *testing.T) {
	for _, args := range [][]string{
		{"show", "g"},
		{"show", "--project", "proj"},
		{"enable"},
		{"disable"},
	} {
		svc := &fakeService{}
		if _, err := execCommand(svc, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
