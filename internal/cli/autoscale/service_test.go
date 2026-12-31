package autoscale

import (
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	project, app    string
	min, max, cpu   int
	info            client.AppInfo
	err             error
	getCalled       bool
	autoscaleCalled bool
}

func (f *fakeClient) GetApp(project, app string) (client.AppInfo, error) {
	f.getCalled = true
	f.project, f.app = project, app
	return f.info, f.err
}

func (f *fakeClient) Autoscale(project, app string, min, max, cpu int) error {
	f.autoscaleCalled = true
	f.project, f.app = project, app
	f.min, f.max, f.cpu = min, max, cpu
	return f.err
}

func TestServiceOffDisablesAutoscale(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	out, err := svc.Apply("p", "web", 0, 0, 0, false, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != "off" {
		t.Fatalf("action = %q", out.Action)
	}
	if !fc.autoscaleCalled || fc.project != "p" || fc.app != "web" || fc.min != 0 || fc.max != 0 || fc.cpu != 0 {
		t.Fatalf("call = %+v", fc)
	}
	if fc.getCalled {
		t.Fatal("GetApp must not be called for --off")
	}
}

func TestServiceShowOffAndShowConfigured(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	out, err := svc.Apply("p", "web", 0, 0, 0, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != "show-off" || !fc.getCalled || fc.project != "p" || fc.app != "web" {
		t.Fatalf("out = %+v call = %+v", out, fc)
	}

	fc = &fakeClient{info: client.AppInfo{Autoscale: &client.AutoscaleInfo{Min: 1, Max: 5, CPU: 70}}}
	svc = NewService(func() (Client, error) { return fc, nil })
	out, err = svc.Apply("p", "web", 0, 0, 0, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != "show" || out.Min != 1 || out.Max != 5 || out.CPU != 70 {
		t.Fatalf("out = %+v", out)
	}
}

func TestServiceSetRequiresAllFlagsAndCallsClient(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Apply("p", "web", 1, 5, 0, true, true, false, false); err == nil || !strings.Contains(err.Error(), "--min, --max, and --cpu are required together") {
		t.Fatalf("err = %v", err)
	}
	if fc.autoscaleCalled || fc.getCalled {
		t.Fatal("partial flags must not hit the API")
	}

	out, err := svc.Apply("p", "web", 1, 5, 70, true, true, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Action != "set" || out.Min != 1 || out.Max != 5 || out.CPU != 70 {
		t.Fatalf("out = %+v", out)
	}
	if !fc.autoscaleCalled || fc.project != "p" || fc.app != "web" || fc.min != 1 || fc.max != 5 || fc.cpu != 70 {
		t.Fatalf("call = %+v", fc)
	}
}

func TestServiceClientErrorWinsBeforeValidation(t *testing.T) {
	wantErr := errors.New("not logged in")
	called := false
	svc := NewService(func() (Client, error) { called = true; return nil, wantErr })
	if _, err := svc.Apply("p", "web", 1, 5, 0, true, true, false, false); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if !called {
		t.Fatal("client factory should be called first")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	for _, off := range []bool{false, true} {
		if _, err := svc.Apply("p", "web", 1, 2, 3, true, true, true, off); !errors.Is(err, wantErr) {
			t.Fatalf("off=%v: err = %v", off, err)
		}
	}
}
