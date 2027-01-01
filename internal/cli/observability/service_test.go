package observability

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	calls []string
	env   string

	project, app, path, id string
	follow                 bool
	tail                   int64
	since                  string

	setHealthErr   error
	metricsInfo    client.MetricsInfo
	appInfo        client.AppInfo
	apps           []client.AppInfo
	samples        []client.MetricSample
	logs           []byte
	err            error
	getAppErr      error
	appMetricsErr  error
	listAppsErr    error
	metricsErr     error
	followLogsErr  error
	runtimeLogsErr error
}

func (f *fakeClient) SetEnv(env string) *client.Client {
	f.env = env
	f.calls = append(f.calls, "SetEnv")
	return nil
}

func (f *fakeClient) SetHealth(project, app, path string) error {
	f.calls = append(f.calls, "SetHealth")
	f.project, f.app, f.path = project, app, path
	return f.setHealthErr
}

func (f *fakeClient) MetricsHistory(project, app string) ([]client.MetricSample, error) {
	f.calls = append(f.calls, "MetricsHistory")
	f.project, f.app = project, app
	return f.samples, f.metricsErr
}

func (f *fakeClient) GetApp(project, app string) (client.AppInfo, error) {
	f.calls = append(f.calls, "GetApp")
	f.project, f.app = project, app
	return f.appInfo, f.getAppErr
}

func (f *fakeClient) AppMetrics(project, app string) (client.MetricsInfo, error) {
	f.calls = append(f.calls, "AppMetrics")
	f.project, f.app = project, app
	if f.appMetricsErr != nil {
		return client.MetricsInfo{}, f.appMetricsErr
	}
	return f.metricsInfo, f.err
}

func (f *fakeClient) ListApps(project string) ([]client.AppInfo, error) {
	f.calls = append(f.calls, "ListApps")
	f.project = project
	if f.listAppsErr != nil {
		return nil, f.listAppsErr
	}
	return f.apps, f.err
}

func (f *fakeClient) DeployLogs(project, app, id string) ([]byte, error) {
	f.calls = append(f.calls, "DeployLogs")
	f.project, f.app, f.id = project, app, id
	return f.logs, f.err
}

func (f *fakeClient) FollowDeployLogs(project, app, id string, w io.Writer) error {
	f.calls = append(f.calls, "FollowDeployLogs")
	f.project, f.app, f.id = project, app, id
	if f.followLogsErr != nil {
		return f.followLogsErr
	}
	_, _ = w.Write(f.logs)
	return f.err
}

func (f *fakeClient) RuntimeLogs(project, app string, follow bool, tail int64, since string, w io.Writer) error {
	f.calls = append(f.calls, "RuntimeLogs")
	f.project, f.app, f.follow, f.tail, f.since = project, app, follow, tail, since
	if f.runtimeLogsErr != nil {
		return f.runtimeLogsErr
	}
	_, _ = w.Write(f.logs)
	return f.err
}

func TestServiceSetHealth(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if err := svc.SetHealth("p", "web", "/healthz"); err != nil {
		t.Fatal(err)
	}
	if len(fc.calls) != 1 || fc.calls[0] != "SetHealth" || fc.project != "p" || fc.app != "web" || fc.path != "/healthz" {
		t.Fatalf("call = %+v", fc)
	}

	wantErr := errors.New("api down")
	svc = NewService(func() (Client, error) { return &fakeClient{setHealthErr: wantErr}, nil })
	if err := svc.SetHealth("p", "web", ""); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}

	authErr := errors.New("not logged in")
	svc = NewService(func() (Client, error) { return nil, authErr })
	if err := svc.SetHealth("p", "web", ""); !errors.Is(err, authErr) {
		t.Fatalf("err = %v, want %v", err, authErr)
	}
}

func TestServiceMetricsAndErrors(t *testing.T) {
	samples := []client.MetricSample{{At: "t1", CPUMillicores: 10, MemoryMiB: 20}}
	fc := &fakeClient{samples: samples}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Metrics("p", "web")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != samples[0] || fc.project != "p" || fc.app != "web" {
		t.Fatalf("got = %+v call = %+v", got, fc)
	}

	wantErr := errors.New("api down")
	svc = NewService(func() (Client, error) { return &fakeClient{metricsErr: wantErr}, nil })
	if _, err := svc.Metrics("p", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}

	authErr := errors.New("not logged in")
	svc = NewService(func() (Client, error) { return nil, authErr })
	if _, err := svc.Metrics("p", "web"); !errors.Is(err, authErr) {
		t.Fatalf("err = %v, want %v", err, authErr)
	}
}

func TestServiceStatusAppFetchesAppThenMetrics(t *testing.T) {
	fc := &fakeClient{
		appInfo:     client.AppInfo{Name: "web"},
		metricsInfo: client.MetricsInfo{Available: true, CPUMillicores: 250, MemoryMiB: 128, DeployCount: 3},
	}
	svc := NewService(func() (Client, error) { return fc, nil })
	st, err := svc.Status("p", "web")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(fc.calls, ",") != "GetApp,AppMetrics" {
		t.Fatalf("calls = %v", fc.calls)
	}
	if fc.project != "p" || fc.app != "web" {
		t.Fatalf("call = %+v", fc)
	}
	if st.App == nil || st.App.Name != "web" || st.Metrics != fc.metricsInfo {
		t.Fatalf("status = %+v", st)
	}
}

func TestServiceStatusErrorsAndList(t *testing.T) {
	wantErr := errors.New("get failed")
	fc := &fakeClient{getAppErr: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Status("p", "web"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if strings.Join(fc.calls, ",") != "GetApp" {
		t.Fatalf("AppMetrics must not be called after GetApp error: %v", fc.calls)
	}

	metricsErr := errors.New("metrics failed")
	fc = &fakeClient{appMetricsErr: metricsErr}
	svc = NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Status("p", "web"); !errors.Is(err, metricsErr) {
		t.Fatalf("err = %v, want %v", err, metricsErr)
	}

	apps := []client.AppInfo{{Name: "api"}, {Name: "web"}}
	fc = &fakeClient{apps: apps}
	svc = NewService(func() (Client, error) { return fc, nil })
	st, err := svc.Status("p", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(fc.calls, ",") != "ListApps" || fc.project != "p" {
		t.Fatalf("call = %+v", fc)
	}
	if st.App != nil || len(st.Apps) != 2 || st.Apps[0].Name != "api" {
		t.Fatalf("status = %+v", st)
	}

	authErr := errors.New("not logged in")
	svc = NewService(func() (Client, error) { return nil, authErr })
	if _, err := svc.Status("p", ""); !errors.Is(err, authErr) {
		t.Fatalf("err = %v, want %v", err, authErr)
	}

	listErr := errors.New("list failed")
	fc = &fakeClient{listAppsErr: listErr}
	svc = NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Status("p", ""); !errors.Is(err, listErr) {
		t.Fatalf("err = %v, want %v", err, listErr)
	}
}

func TestServiceLogsSetsEnvAndPreservesValidationOrder(t *testing.T) {
	authErr := errors.New("not logged in")
	svc := NewService(func() (Client, error) { return nil, authErr })
	var out bytes.Buffer
	if err := svc.Logs("p", "web", "prod", "d1", false, 100, "15m", &out); !errors.Is(err, authErr) {
		t.Fatalf("client error must win before validation: %v", err)
	}

	fc := &fakeClient{}
	svc = NewService(func() (Client, error) { return fc, nil })
	for _, tc := range []struct {
		deploy string
		tail   int64
		since  string
	}{
		{"d1", 100, ""},
		{"d1", 0, "15m"},
	} {
		out.Reset()
		fc.calls = nil
		if err := svc.Logs("p", "web", "prod", tc.deploy, false, tc.tail, tc.since, &out); err == nil ||
			!strings.Contains(err.Error(), "--tail/--since apply to runtime logs only") {
			t.Fatalf("deploy=%q tail=%d since=%q: err = %v", tc.deploy, tc.tail, tc.since, err)
		}
		if fc.env != "prod" {
			t.Fatalf("env = %q, want prod before validation", fc.env)
		}
		if strings.Join(fc.calls, ",") != "SetEnv" {
			t.Fatalf("validation must not hit log endpoints: %v", fc.calls)
		}
	}
}

func TestServiceLogsDispatchesModes(t *testing.T) {
	fc := &fakeClient{logs: []byte("line one\n")}
	svc := NewService(func() (Client, error) { return fc, nil })

	var out bytes.Buffer
	if err := svc.Logs("p", "web", "prod", "d1", false, 0, "", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "line one\n" || fc.project != "p" || fc.app != "web" || fc.id != "d1" || fc.env != "prod" {
		t.Fatalf("out = %q call = %+v", out.String(), fc)
	}
	if strings.Join(fc.calls, ",") != "SetEnv,DeployLogs" {
		t.Fatalf("calls = %v", fc.calls)
	}

	fc = &fakeClient{logs: []byte("build stream\n")}
	svc = NewService(func() (Client, error) { return fc, nil })
	out.Reset()
	if err := svc.Logs("p", "web", "", "d1", true, 0, "", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "build stream\n" || strings.Join(fc.calls, ",") != "SetEnv,FollowDeployLogs" || fc.id != "d1" {
		t.Fatalf("out = %q call = %+v", out.String(), fc)
	}

	fc = &fakeClient{logs: []byte("runtime\n")}
	svc = NewService(func() (Client, error) { return fc, nil })
	out.Reset()
	if err := svc.Logs("p", "web", "staging", "", true, 200, "15m", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "runtime\n" || strings.Join(fc.calls, ",") != "SetEnv,RuntimeLogs" {
		t.Fatalf("out = %q call = %+v", out.String(), fc)
	}
	if fc.env != "staging" || !fc.follow || fc.tail != 200 || fc.since != "15m" {
		t.Fatalf("call = %+v", fc)
	}
}

func TestServiceLogsPropagatesErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, tc := range []struct {
		name string
		fc   *fakeClient
		env  string
		dpl  string
		fol  bool
	}{
		{"deploy fetch", &fakeClient{err: wantErr}, "", "d1", false},
		{"follow deploy", &fakeClient{followLogsErr: wantErr}, "", "d1", true},
		{"runtime", &fakeClient{runtimeLogsErr: wantErr}, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewService(func() (Client, error) { return tc.fc, nil })
			var out bytes.Buffer
			if err := svc.Logs("p", "web", tc.env, tc.dpl, tc.fol, 0, "", &out); !errors.Is(err, wantErr) {
				t.Fatalf("err = %v, want %v", err, wantErr)
			}
		})
	}

	authErr := errors.New("not logged in")
	svc := NewService(func() (Client, error) { return nil, authErr })
	var out bytes.Buffer
	if err := svc.Logs("p", "web", "", "", false, 0, "", &out); !errors.Is(err, authErr) {
		t.Fatalf("err = %v, want %v", err, authErr)
	}
}
