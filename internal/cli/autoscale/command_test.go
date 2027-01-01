package autoscale

import (
	"bytes"
	"errors"
	"testing"
)

type fakeService struct {
	project, app                string
	min, max, cpu               int
	minSet, maxSet, cpuSet, off bool
	out                         Outcome
	err                         error
	called                      bool
}

func (f *fakeService) Apply(project, app string, min, max, cpu int, minSet, maxSet, cpuSet, off bool) (Outcome, error) {
	f.called = true
	f.project, f.app = project, app
	f.min, f.max, f.cpu = min, max, cpu
	f.minSet, f.maxSet, f.cpuSet, f.off = minSet, maxSet, cpuSet, off
	return f.out, f.err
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

func TestCommandShowAndSetFlags(t *testing.T) {
	svc := &fakeService{out: Outcome{Action: "show", Min: 1, Max: 5, CPU: 70}}
	out, err := execCommand(svc, "web", "--project", "p")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.called || svc.project != "p" || svc.app != "web" {
		t.Fatalf("call = %+v", svc)
	}
	if svc.minSet || svc.maxSet || svc.cpuSet || svc.off {
		t.Fatalf("flags = %+v", svc)
	}
	if out != "autoscale: 1-5 @70% cpu\n" {
		t.Fatalf("output = %q", out)
	}

	svc = &fakeService{out: Outcome{Action: "set", Min: 2, Max: 4, CPU: 50}}
	out, err = execCommand(svc, "web", "--project", "p", "--min", "2", "--max", "4", "--cpu", "50")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.minSet || !svc.maxSet || !svc.cpuSet || svc.off || svc.min != 2 || svc.max != 4 || svc.cpu != 50 {
		t.Fatalf("flags = %+v", svc)
	}
	if out != "autoscale set: 2-4 @50% cpu\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandOffAndShowOffOutput(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   string
	}{
		{"off", "autoscale off\n"},
		{"show-off", "autoscale: off\n"},
	} {
		svc := &fakeService{out: Outcome{Action: tc.action}}
		args := []string{"web", "--project", "p"}
		if tc.action == "off" {
			args = append(args, "--off")
		}
		out, err := execCommand(svc, args...)
		if err != nil {
			t.Fatal(err)
		}
		if out != tc.want {
			t.Fatalf("%s output = %q, want %q", tc.action, out, tc.want)
		}
	}
}

func TestCommandPropagatesErrorAndValidatesArgsFlags(t *testing.T) {
	wantErr := errors.New("api down")
	svc := &fakeService{err: wantErr}
	if _, err := execCommand(svc, "web", "--project", "p", "--off"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if _, err := execCommand(&fakeService{}, "web"); err == nil {
		t.Fatal("missing --project should error")
	}
	if _, err := execCommand(&fakeService{}, "--project", "p"); err == nil {
		t.Fatal("missing app arg should error")
	}
	if _, err := execCommand(&fakeService{}, "web", "extra", "--project", "p"); err == nil {
		t.Fatal("extra arg should error")
	}
}
