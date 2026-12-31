package node

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	actionName, action string
	force              bool
	timeoutSec         int
	nodes              []client.Node
	ip, token          string
	joinErr            error
	drainDone          bool
	drainErr           error
	waitTimeout        time.Duration
	changeLines        []string
	err                error
}

func (f *fakeService) NodeAction(name, action string, force bool, timeoutSec int) error {
	f.actionName, f.action, f.force, f.timeoutSec = name, action, force, timeoutSec
	return f.err
}

func (f *fakeService) ListNodes() ([]client.Node, error) {
	return f.nodes, f.err
}

func (f *fakeService) JoinInfo(ctx context.Context, ip string) (string, string, error) {
	if ip == "" {
		return f.ip, f.token, f.joinErr
	}
	return ip, f.token, f.joinErr
}

func (f *fakeService) WaitDrain(name string, timeout time.Duration, onChange func(line string)) (bool, error) {
	f.waitTimeout = timeout
	for _, l := range f.changeLines {
		if onChange != nil {
			onChange(l)
		}
	}
	return f.drainDone, f.drainErr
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

func TestCommandLsRendersTable(t *testing.T) {
	svc := &fakeService{nodes: []client.Node{
		{Name: "cp1", Role: "control-plane", Ready: true, IP: "1.2.3.4", Version: "v1.32.5+k3s1"},
		{Name: "agent1", Role: "agent", Ready: false, IP: "10.0.0.5", Version: "v1.32.5+k3s1", GPU: true, GPUCapacity: 2},
	}}
	out, err := execCommand(svc, "ls")
	if err != nil {
		t.Fatalf("node ls: %v", err)
	}
	for _, want := range []string{"NAME", "ROLE", "STATUS", "IP", "GPU", "VERSION",
		"cp1", "control-plane", "Ready", "1.2.3.4", "agent1", "agent", "NotReady", "10.0.0.5", "2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in output, got %q", want, out)
		}
	}
}

func TestCommandLsPropagatesError(t *testing.T) {
	wantErr := errors.New("api down")
	if _, err := execCommand(&fakeService{err: wantErr}, "ls"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestCommandCordonAndUncordon(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "cordon", "cp1")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.actionNameIs("cp1", "cordon") || out != "cp1 cordoned\n" {
		t.Fatalf("action=%q/%q out=%q", svc.actionName, svc.action, out)
	}

	svc = &fakeService{}
	out, err = execCommand(svc, "uncordon", "cp1")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.actionNameIs("cp1", "uncordon") || out != "cp1 uncordoned\n" {
		t.Fatalf("action=%q/%q out=%q", svc.actionName, svc.action, out)
	}
}

func (f *fakeService) actionNameIs(name, action string) bool {
	return f.actionName == name && f.action == action
}

func TestCommandDrainNoWait(t *testing.T) {
	svc := &fakeService{}
	out, err := execCommand(svc, "drain", "cp1", "--force", "--no-wait", "--timeout", "2m")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.actionNameIs("cp1", "drain") || !svc.force || svc.timeoutSec != 120 {
		t.Fatalf("action=%q/%q force=%v timeout=%d", svc.actionName, svc.action, svc.force, svc.timeoutSec)
	}
	if out != "draining cp1.\n" {
		t.Fatalf("out = %q", out)
	}
}

func TestCommandDrainPrintsChangedProgressAndDone(t *testing.T) {
	svc := &fakeService{
		drainDone:   true,
		changeLines: []string{"  evicted 0/2", "  evicted 0/2", "  evicted 2/2"},
	}
	out, err := execCommand(svc, "drain", "cp1")
	if err != nil {
		t.Fatal(err)
	}
	want := "draining cp1.\n  evicted 0/2\n  evicted 2/2\ncp1 drained - run `luncur node uncordon cp1` when maintenance is over\n"
	if out != want {
		t.Fatalf("out = %q, want %q", out, want)
	}
}

func TestCommandDrainPropagatesActionAndWaitErrors(t *testing.T) {
	wantErr := errors.New("boom")
	for _, svc := range []*fakeService{{err: wantErr}, {drainErr: wantErr}} {
		if _, err := execCommand(svc, "drain", "cp1"); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
	}
}

func TestCommandJoinCommandPrintsInvocation(t *testing.T) {
	svc := &fakeService{ip: "1.2.3.4", token: "tok"}
	out, err := execCommand(svc, "join-command")
	if err != nil {
		t.Fatal(err)
	}
	want := "run this on the new VPS (as root):\n\n  luncur join https://1.2.3.4:6443 --token tok\n"
	if out != want {
		t.Fatalf("out = %q, want %q", out, want)
	}

	out, err = execCommand(svc, "join-command", "--ip", "5.6.7.8")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "https://5.6.7.8:6443") {
		t.Fatalf("out = %q", out)
	}
}

func TestCommandJoinCommandPropagatesError(t *testing.T) {
	wantErr := errors.New("linux only")
	if _, err := execCommand(&fakeService{joinErr: wantErr}, "join-command"); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestCommandRequiresArgs(t *testing.T) {
	for _, args := range [][]string{
		{"ls", "extra"},
		{"cordon"},
		{"uncordon"},
		{"drain"},
		{"join-command", "extra"},
	} {
		if _, err := execCommand(&fakeService{}, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
