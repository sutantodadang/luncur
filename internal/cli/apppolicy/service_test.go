package apppolicy

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	env        string
	getCalled  bool
	setCalled  bool
	setProject string
	setApp     string
	patch      map[string]any
	policy     client.AppPolicy
	err        error
}

func (f *fakeClient) SetEnv(env string) *client.Client {
	f.env = env
	return nil
}

func (f *fakeClient) GetPolicy(project, app string) (client.AppPolicy, error) {
	f.getCalled = true
	return f.policy, f.err
}

func (f *fakeClient) SetPolicy(project, app string, patch map[string]any) (client.AppPolicy, error) {
	f.setCalled = true
	f.setProject, f.setApp = project, app
	f.patch = patch
	return f.policy, f.err
}

func TestServiceUpdateShowsPolicyWithoutOptions(t *testing.T) {
	fc := &fakeClient{policy: client.AppPolicy{Strategy: "rolling"}}
	svc := NewService(func() (Client, error) { return fc, nil })

	got, err := svc.Update("shop", "prod", "web", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.policy) {
		t.Fatalf("policy = %+v", got)
	}
	if fc.env != "prod" {
		t.Fatalf("env = %q, want prod", fc.env)
	}
	if !fc.getCalled || fc.setCalled {
		t.Fatalf("getCalled=%v setCalled=%v, want get only", fc.getCalled, fc.setCalled)
	}
}

func TestServiceUpdateSendsPatch(t *testing.T) {
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return fc, nil })

	on := true
	timeout := 10 * time.Minute
	probe := "auto"
	security := "restricted"
	strategy := "canary"
	steps := "10,50"
	interval := 2 * time.Minute
	minSuccess := 90
	keep := 5 * time.Minute
	opts := Options{
		AutoRollback:     &on,
		RolloutTimeout:   &timeout,
		Probe:            &probe,
		Security:         &security,
		Strategy:         &strategy,
		CanarySteps:      &steps,
		CanaryInterval:   &interval,
		CanaryMinSuccess: &minSuccess,
		BlueGreenKeep:    &keep,
	}
	if _, err := svc.Update("shop", "staging", "web", opts); err != nil {
		t.Fatal(err)
	}
	if fc.env != "staging" {
		t.Fatalf("env = %q", fc.env)
	}
	if !fc.setCalled || fc.getCalled {
		t.Fatalf("setCalled=%v getCalled=%v, want set only", fc.setCalled, fc.getCalled)
	}
	if fc.setProject != "shop" || fc.setApp != "web" {
		t.Fatalf("target = %s/%s", fc.setProject, fc.setApp)
	}
	want := map[string]any{
		"auto_rollback":      true,
		"rollout_timeout":    600,
		"probe":              "auto",
		"security":           "restricted",
		"strategy":           "canary",
		"canary_steps":       "10,50",
		"canary_interval":    120,
		"canary_min_success": 90,
		"bluegreen_keep":     300,
	}
	if !reflect.DeepEqual(fc.patch, want) {
		t.Fatalf("patch = %#v, want %#v", fc.patch, want)
	}
}

func TestServiceUpdatePropagatesClientError(t *testing.T) {
	wantErr := errors.New("client unavailable")
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.Update("p", "", "a", Options{}); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestParseOnOff(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
		ok   bool
	}{
		{"on", true, true}, {"YES", true, true}, {"true", true, true},
		{"off", false, true}, {"No", false, true}, {"false", false, true},
		{"maybe", false, false},
	} {
		got, err := ParseOnOff(tc.in)
		if (err == nil) != tc.ok {
			t.Fatalf("ParseOnOff(%q) err = %v", tc.in, err)
		}
		if tc.ok && got != tc.want {
			t.Fatalf("ParseOnOff(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFormatPolicy(t *testing.T) {
	rolling := client.AppPolicy{
		AutoRollback: true, RolloutTimeout: 600, Probe: "auto",
		Security: "baseline", Strategy: "rolling",
	}
	wantRolling := "auto-rollback:   on\n" +
		"rollout-timeout: 10m0s\n" +
		"probe:           auto\n" +
		"security:        baseline\n" +
		"strategy:        rolling\n"
	if got := FormatPolicy(rolling); got != wantRolling {
		t.Fatalf("rolling output:\n%s\nwant:\n%s", got, wantRolling)
	}

	canary := client.AppPolicy{
		Strategy: "canary", CanarySteps: []int{10, 50},
		CanaryInterval: 120, CanaryMinSuccess: 80,
	}
	if got := FormatPolicy(canary); !contains(got, "canary:          10% → 50%, 2m0s per step, min success 80%") {
		t.Fatalf("canary output = %q", got)
	}

	bluegreen := client.AppPolicy{Strategy: "bluegreen", BlueGreenKeep: 300}
	if got := FormatPolicy(bluegreen); !contains(got, "bluegreen-keep:  5m0s") {
		t.Fatalf("bluegreen output = %q", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
