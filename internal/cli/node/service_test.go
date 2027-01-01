package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	actionName, action string
	force              bool
	timeoutSec         int
	nodes              []client.Node
	actionErr          error
	listErr            error
	listCalls          int
}

func (f *fakeClient) NodeAction(name, action string, force bool, timeoutSec int) error {
	f.actionName, f.action, f.force, f.timeoutSec = name, action, force, timeoutSec
	return f.actionErr
}

func (f *fakeClient) ListNodes() ([]client.Node, error) {
	f.listCalls++
	return f.nodes, f.listErr
}

func newTestService(fc *fakeClient, clientErr error, token string, tokenErr error, ip string, ipErr error) *service {
	return NewService(
		func() (Client, error) {
			if clientErr != nil {
				return nil, clientErr
			}
			return fc, nil
		},
		func() (string, error) { return token, tokenErr },
		func(context.Context) (string, error) { return ip, ipErr },
	).(*service)
}

func TestServiceNodeActionPropagatesClientErrors(t *testing.T) {
	wantErr := errors.New("not logged in")
	svc := newTestService(&fakeClient{}, wantErr, "tok", nil, "1.2.3.4", nil)
	if err := svc.NodeAction("cp1", "cordon", false, 0); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func TestServiceNodeActionPassesArguments(t *testing.T) {
	fc := &fakeClient{}
	svc := newTestService(fc, nil, "tok", nil, "1.2.3.4", nil)
	if err := svc.NodeAction("cp1", "drain", true, 300); err != nil {
		t.Fatal(err)
	}
	if fc.actionName != "cp1" || fc.action != "drain" || !fc.force || fc.timeoutSec != 300 {
		t.Fatalf("client got name=%q action=%q force=%v timeout=%d", fc.actionName, fc.action, fc.force, fc.timeoutSec)
	}
}

func TestServiceJoinInfoRefusesNonLinux(t *testing.T) {
	svc := newTestService(&fakeClient{}, nil, "tok", nil, "1.2.3.4", nil)
	svc.goos = "windows"
	_, _, err := svc.JoinInfo(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "linux") {
		t.Fatalf("want linux-only error, got %v", err)
	}
}

func TestServiceJoinInfoReadsTokenAndDetectsIP(t *testing.T) {
	svc := newTestService(&fakeClient{}, nil, "tok", nil, "1.2.3.4", nil)
	svc.goos = "linux"
	ip, token, err := svc.JoinInfo(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if ip != "1.2.3.4" || token != "tok" {
		t.Fatalf("got ip=%q token=%q", ip, token)
	}
}

func TestServiceJoinInfoUsesExplicitIP(t *testing.T) {
	svc := newTestService(&fakeClient{}, nil, "tok", nil, "1.2.3.4", nil)
	svc.goos = "linux"
	svc.detectIP = func(context.Context) (string, error) {
		t.Fatal("detectIP must not be called with explicit --ip")
		return "", nil
	}
	ip, token, err := svc.JoinInfo(context.Background(), "5.6.7.8")
	if err != nil {
		t.Fatal(err)
	}
	if ip != "5.6.7.8" || token != "tok" {
		t.Fatalf("got ip=%q token=%q", ip, token)
	}
}

func TestServiceJoinInfoWrapsTokenErrorBeforeDetectingIP(t *testing.T) {
	svc := newTestService(&fakeClient{}, nil, "", errors.New("missing file"), "1.2.3.4", nil)
	svc.goos = "linux"
	svc.detectIP = func(context.Context) (string, error) {
		t.Fatal("detectIP must not be called after token error")
		return "", nil
	}
	_, _, err := svc.JoinInfo(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "read node token: missing file (is this the K3s server machine?)") {
		t.Fatalf("err = %v", err)
	}
}

func TestServiceJoinInfoReturnsDetectIPError(t *testing.T) {
	wantErr := errors.New("connect to kubernetes: no kubeconfig (use --ip)")
	svc := newTestService(&fakeClient{}, nil, "tok", nil, "", wantErr)
	svc.goos = "linux"
	_, _, err := svc.JoinInfo(context.Background(), "")
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

func drainNode(state string, evicted, total int, blocked []string, errMsg string) []client.Node {
	n := client.Node{Name: "cp1"}
	n.Drain = &struct {
		State   string   `json:"state"`
		Total   int      `json:"total"`
		Evicted int      `json:"evicted"`
		Blocked []string `json:"blocked"`
		Error   string   `json:"error"`
	}{State: state, Total: total, Evicted: evicted, Blocked: blocked, Error: errMsg}
	return []client.Node{n}
}

func TestServiceWaitDrainReportsProgressUntilDone(t *testing.T) {
	polls := [][]client.Node{
		drainNode("running", 1, 3, []string{"pdb-a"}, ""),
		drainNode("done", 3, 3, nil, ""),
	}
	svc := newTestService(&fakeClient{}, nil, "tok", nil, "1.2.3.4", nil)
	svc.sleep = func(time.Duration) {}
	now := time.Unix(0, 0)
	svc.now = func() time.Time { return now }
	stateful := &sequenceClient{polls: polls}
	svc.client = func() (Client, error) { return stateful, nil }

	var lines []string
	done, err := svc.WaitDrain("cp1", time.Minute, func(line string) { lines = append(lines, line) })
	if err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %q", lines)
	}
	if lines[0] != "  evicted 1/3\n  blocked: pdb-a" || lines[1] != "  evicted 3/3" {
		t.Fatalf("lines = %q", lines)
	}
}

type sequenceClient struct {
	polls [][]client.Node
	idx   int
}

func (s *sequenceClient) NodeAction(string, string, bool, int) error { return nil }

func (s *sequenceClient) ListNodes() ([]client.Node, error) {
	if s.idx >= len(s.polls) {
		return s.polls[len(s.polls)-1], nil
	}
	n := s.polls[s.idx]
	s.idx++
	return n, nil
}

func TestServiceWaitDrainFailedAndTimeout(t *testing.T) {
	fc := &fakeClient{}
	svc := newTestService(fc, nil, "tok", nil, "1.2.3.4", nil)
	svc.sleep = func(time.Duration) {}
	now := time.Unix(0, 0)
	svc.now = func() time.Time { return now }

	fc.nodes = drainNode("failed", 0, 1, nil, "pdb stuck")
	done, err := svc.WaitDrain("cp1", time.Minute, nil)
	if done || err == nil || err.Error() != "drain failed: pdb stuck" {
		t.Fatalf("done=%v err=%v", done, err)
	}

	// Exhaust the deadline without a matching node: advance clock on each ListNodes.
	calls := 0
	svc.client = func() (Client, error) {
		return listFunc(func() ([]client.Node, error) {
			calls++
			now = now.Add(time.Hour)
			return nil, nil
		}), nil
	}
	done, err = svc.WaitDrain("cp1", time.Minute, nil)
	if done || err == nil || err.Error() != "timed out following the drain of cp1" {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
}

type listFunc func() ([]client.Node, error)

func (f listFunc) NodeAction(string, string, bool, int) error { return nil }
func (f listFunc) ListNodes() ([]client.Node, error)          { return f() }

func TestServiceWaitDrainPropagatesListError(t *testing.T) {
	wantErr := errors.New("api down")
	fc := &fakeClient{listErr: wantErr}
	svc := newTestService(fc, nil, "tok", nil, "1.2.3.4", nil)
	svc.sleep = func(time.Duration) {}
	done, err := svc.WaitDrain("cp1", time.Minute, nil)
	if done || !errors.Is(err, wantErr) {
		t.Fatalf("done=%v err=%v", done, err)
	}
}
