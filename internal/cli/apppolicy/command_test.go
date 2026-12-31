package apppolicy

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeUpdater struct {
	project, env, app string
	opts              Options
	policy            client.AppPolicy
	err               error
}

func (f *fakeUpdater) Update(project, env, app string, opts Options) (client.AppPolicy, error) {
	f.project, f.env, f.app, f.opts = project, env, app, opts
	return f.policy, f.err
}

func execCommand(updater Updater, args ...string) (string, error) {
	cmd := NewCommand(updater)
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestCommandShowsPolicy(t *testing.T) {
	u := &fakeUpdater{policy: client.AppPolicy{
		AutoRollback: false, RolloutTimeout: 600, Probe: "auto",
		Security: "baseline", Strategy: "rolling",
	}}
	out, err := execCommand(u, "web", "--project", "shop", "--env", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if u.project != "shop" || u.env != "prod" || u.app != "web" {
		t.Fatalf("target = %s/%s/%s", u.project, u.env, u.app)
	}
	if u.opts != (Options{}) {
		t.Fatalf("opts = %+v, want empty", u.opts)
	}
	if !strings.Contains(out, "auto-rollback:   off") || !strings.Contains(out, "strategy:        rolling") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandBuildsOptionsFromChangedFlags(t *testing.T) {
	u := &fakeUpdater{policy: client.AppPolicy{Strategy: "canary", CanarySteps: []int{10, 50}, CanaryInterval: 120, CanaryMinSuccess: 90}}
	out, err := execCommand(u, "web", "--project", "shop",
		"--auto-rollback", "off",
		"--rollout-timeout", "15m",
		"--probe", "off",
		"--security", "relaxed",
		"--strategy", "canary",
		"--canary-steps", "10,50",
		"--canary-interval", "2m",
		"--canary-min-success", "90",
		"--bluegreen-keep", "5m")
	if err != nil {
		t.Fatal(err)
	}
	if u.opts.AutoRollback == nil || *u.opts.AutoRollback {
		t.Fatalf("AutoRollback = %v", u.opts.AutoRollback)
	}
	if u.opts.RolloutTimeout == nil || *u.opts.RolloutTimeout != 15*time.Minute {
		t.Fatalf("RolloutTimeout = %v", u.opts.RolloutTimeout)
	}
	if u.opts.Probe == nil || *u.opts.Probe != "off" {
		t.Fatalf("Probe = %v", u.opts.Probe)
	}
	if u.opts.Security == nil || *u.opts.Security != "relaxed" {
		t.Fatalf("Security = %v", u.opts.Security)
	}
	if u.opts.Strategy == nil || *u.opts.Strategy != "canary" {
		t.Fatalf("Strategy = %v", u.opts.Strategy)
	}
	if u.opts.CanarySteps == nil || *u.opts.CanarySteps != "10,50" {
		t.Fatalf("CanarySteps = %v", u.opts.CanarySteps)
	}
	if u.opts.CanaryInterval == nil || *u.opts.CanaryInterval != 2*time.Minute {
		t.Fatalf("CanaryInterval = %v", u.opts.CanaryInterval)
	}
	if u.opts.CanaryMinSuccess == nil || *u.opts.CanaryMinSuccess != 90 {
		t.Fatalf("CanaryMinSuccess = %v", u.opts.CanaryMinSuccess)
	}
	if u.opts.BlueGreenKeep == nil || *u.opts.BlueGreenKeep != 5*time.Minute {
		t.Fatalf("BlueGreenKeep = %v", u.opts.BlueGreenKeep)
	}
	if !strings.Contains(out, "canary:          10% → 50%, 2m0s per step, min success 90%") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandRejectsBadAutoRollbackBeforeCallingService(t *testing.T) {
	u := &fakeUpdater{}
	_, err := execCommand(u, "web", "--project", "shop", "--auto-rollback", "maybe")
	if err == nil || !strings.Contains(err.Error(), "--auto-rollback") {
		t.Fatalf("err = %v", err)
	}
	if u.app != "" {
		t.Fatal("service must not be called on invalid flag")
	}
}

func TestCommandPropagatesUpdateError(t *testing.T) {
	wantErr := errors.New("api down")
	u := &fakeUpdater{err: wantErr}
	if _, err := execCommand(u, "web", "--project", "shop"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestCommandRequiresProjectFlag(t *testing.T) {
	u := &fakeUpdater{}
	if _, err := execCommand(u, "web"); err == nil {
		t.Fatal("expected required --project error")
	}
}
