package observability

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	calls   []string
	project string
	app     string
	path    string
	env     string
	deploy  string
	follow  bool
	tail    int64
	since   string

	status  Status
	samples []client.MetricSample
	logs    string
	err     error
}

func (f *fakeService) SetHealth(project, app, path string) error {
	f.calls = append(f.calls, "SetHealth")
	f.project, f.app, f.path = project, app, path
	return f.err
}

func (f *fakeService) Metrics(project, app string) ([]client.MetricSample, error) {
	f.calls = append(f.calls, "Metrics")
	f.project, f.app = project, app
	return f.samples, f.err
}

func (f *fakeService) Status(project, app string) (Status, error) {
	f.calls = append(f.calls, "Status")
	f.project, f.app = project, app
	return f.status, f.err
}

func (f *fakeService) Logs(project, app, env, deploy string, follow bool, tail int64, since string, w io.Writer) error {
	f.calls = append(f.calls, "Logs")
	f.project, f.app, f.env, f.deploy = project, app, env, deploy
	f.follow, f.tail, f.since = follow, tail, since
	if f.err == nil {
		_, _ = io.WriteString(w, f.logs)
	}
	return f.err
}

func execCmd(cmd *cobra.Command, args ...string) (string, error) {
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestHealthCommandFlagMatrixAndOutput(t *testing.T) {
	svc := &fakeService{}
	out, err := execCmd(NewHealthCommand(svc), "web", "--project", "p", "--path", "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if out != "health check: /healthz\n" {
		t.Fatalf("output = %q", out)
	}
	if strings.Join(svc.calls, ",") != "SetHealth" || svc.project != "p" || svc.app != "web" || svc.path != "/healthz" {
		t.Fatalf("call = %+v", svc)
	}

	svc = &fakeService{}
	out, err = execCmd(NewHealthCommand(svc), "web", "--project", "p", "--off")
	if err != nil {
		t.Fatal(err)
	}
	if out != "health check: off\n" {
		t.Fatalf("output = %q", out)
	}
	if svc.path != "" {
		t.Fatalf("path = %q, want empty", svc.path)
	}

	for _, args := range [][]string{
		{"web", "--project", "p"},
		{"web", "--project", "p", "--path", "/healthz", "--off"},
	} {
		svc = &fakeService{}
		if _, err := execCmd(NewHealthCommand(svc), args...); err == nil ||
			!strings.Contains(err.Error(), "specify exactly one of --path or --off") {
			t.Fatalf("args=%v: err = %v", args, err)
		}
		if len(svc.calls) != 0 {
			t.Fatalf("args=%v: invalid flags must not call service", args)
		}
	}
}

func TestHealthCommandErrorAndValidation(t *testing.T) {
	wantErr := errors.New("api down")
	svc := &fakeService{err: wantErr}
	if _, err := execCmd(NewHealthCommand(svc), "web", "--project", "p", "--off"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}

	for _, args := range [][]string{
		{"web", "--off"},
		{"--project", "p", "--off"},
		{"web", "extra", "--project", "p", "--off"},
	} {
		if _, err := execCmd(NewHealthCommand(&fakeService{}), args...); err == nil {
			t.Fatalf("args=%v: want error", args)
		}
	}
}

func TestStatusCommandAppDetail(t *testing.T) {
	svc := &fakeService{status: Status{
		App: &client.AppInfo{
			Name: "api", Status: "running", Replicas: 2, Image: "img:1", URL: "https://api.example.com", Seq: 7,
		},
		Metrics: client.MetricsInfo{Available: true, CPUMillicores: 250, MemoryMiB: 128, DeployCount: 3},
	}}
	out, err := execCmd(NewStatusCommand(svc), "api", "--project", "p")
	if err != nil {
		t.Fatal(err)
	}
	want := "app:      api\nstatus:   running\nreplicas: 2\nimage:    img:1\nurl:      https://api.example.com\n" +
		"deploy:   #7\ncpu:      250m\nmemory:   128Mi\ndeploys:  3\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	if svc.project != "p" || svc.app != "api" {
		t.Fatalf("call = %+v", svc)
	}

	svc = &fakeService{status: Status{
		App: &client.AppInfo{Name: "api", Status: "never_deployed", Replicas: 1, Image: "img:1", URL: "https://api.example.com"},
	}}
	out, err = execCmd(NewStatusCommand(svc), "api", "--project", "p")
	if err != nil {
		t.Fatal(err)
	}
	want = "app:      api\nstatus:   never_deployed\nreplicas: 1\nimage:    img:1\nurl:      https://api.example.com\n" +
		"metrics:  unavailable\ndeploys:  0\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestStatusCommandListAndErrors(t *testing.T) {
	svc := &fakeService{status: Status{Apps: []client.AppInfo{
		{Name: "api", Replicas: 2, URL: "https://api.example.com"},
		{Name: "web", Replicas: 1, URL: "https://web.example.com"},
	}}}
	out, err := execCmd(NewStatusCommand(svc), "--project", "p")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"NAME", "REPLICAS", "URL", "api", "web", "https://web.example.com"} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in output %q", want, out)
		}
	}
	if svc.app != "" || svc.project != "p" {
		t.Fatalf("call = %+v", svc)
	}

	wantErr := errors.New("api down")
	if _, err := execCmd(NewStatusCommand(&fakeService{err: wantErr}), "api", "--project", "p"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	for _, args := range [][]string{
		{"api"},
		{"api", "extra", "--project", "p"},
	} {
		if _, err := execCmd(NewStatusCommand(&fakeService{}), args...); err == nil {
			t.Fatalf("args=%v: want error", args)
		}
	}
}

func TestMetricsCommandRenderingAndErrors(t *testing.T) {
	svc := &fakeService{}
	out, err := execCmd(NewMetricsCommand(svc), "web", "--project", "p")
	if err != nil {
		t.Fatal(err)
	}
	if out != "no samples yet - the server collects one every 15s.\n" {
		t.Fatalf("output = %q", out)
	}

	at := "2026-01-02T03:04:05Z"
	local := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Local().Format("15:04:05")
	svc = &fakeService{samples: []client.MetricSample{
		{At: at, CPUMillicores: 125, MemoryMiB: 64},
		{At: "raw-time", CPUMillicores: 250, MemoryMiB: 128},
	}}
	out, err = execCmd(NewMetricsCommand(svc), "web", "--project", "p")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"TIME", "CPU", "MEMORY", local, "125m", "64Mi", "raw-time", "250m", "128Mi"} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in output %q", want, out)
		}
	}
	if svc.project != "p" || svc.app != "web" || strings.Join(svc.calls, ",") != "Metrics" {
		t.Fatalf("call = %+v", svc)
	}

	wantErr := errors.New("api down")
	if _, err := execCmd(NewMetricsCommand(&fakeService{err: wantErr}), "web", "--project", "p"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	for _, args := range [][]string{
		{"web"},
		{"--project", "p"},
		{"web", "extra", "--project", "p"},
	} {
		if _, err := execCmd(NewMetricsCommand(&fakeService{}), args...); err == nil {
			t.Fatalf("args=%v: want error", args)
		}
	}
}

func TestLogsCommandFlagsOutputAndErrors(t *testing.T) {
	svc := &fakeService{logs: "line one\n"}
	out, err := execCmd(NewLogsCommand(svc), "web", "--project", "p", "--env", "prod",
		"--deploy", "d1", "--follow", "--tail", "200", "--since", "15m")
	if err != nil {
		t.Fatal(err)
	}
	if out != "line one\n" {
		t.Fatalf("output = %q", out)
	}
	if strings.Join(svc.calls, ",") != "Logs" || svc.project != "p" || svc.app != "web" ||
		svc.env != "prod" || svc.deploy != "d1" || !svc.follow || svc.tail != 200 || svc.since != "15m" {
		t.Fatalf("call = %+v", svc)
	}

	wantErr := errors.New("api down")
	if _, err := execCmd(NewLogsCommand(&fakeService{err: wantErr}), "web", "--project", "p"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	for _, args := range [][]string{
		{"web"},
		{"--project", "p"},
		{"web", "extra", "--project", "p"},
	} {
		if _, err := execCmd(NewLogsCommand(&fakeService{}), args...); err == nil {
			t.Fatalf("args=%v: want error", args)
		}
	}
}
