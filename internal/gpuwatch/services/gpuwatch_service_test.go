package services

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/gpuwatch/repositories"
	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeRepo struct {
	mu sync.Mutex

	nodes      []repositories.Node
	nodesErr   error
	listCalls  int
	renderErr  error
	renderObjs []render.Object
	renderCall int
	applyErr   error
	applyCalls int
	applyNS    string

	busy     map[string]bool
	stuck    []string
	busyErr  error
	busyCall int

	instances  []store.GPUInstance
	listErr    error
	settings   map[string]string
	settingErr error

	destroyErr  map[string]error
	destroyCall []string
	markErr     error
	markCalls   []int64

	applied chan struct{}
	listed  chan struct{}
}

func (f *fakeRepo) ListNodes(context.Context) ([]repositories.Node, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	return f.nodes, f.nodesErr
}

func (f *fakeRepo) RenderGPUObjects(string) ([]render.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renderCall++
	if f.renderErr != nil {
		return nil, f.renderErr
	}
	if f.renderObjs != nil {
		return f.renderObjs, nil
	}
	return []render.Object{{Kind: "RuntimeClass"}, {Kind: "DaemonSet"}}, nil
}

func (f *fakeRepo) ApplyGPUObjects(_ context.Context, namespace string, _ []render.Object) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applyCalls++
	f.applyNS = namespace
	if f.applied != nil {
		select {
		case f.applied <- struct{}{}:
		default:
		}
	}
	return f.applyErr
}

func (f *fakeRepo) GPUBusyNodes(context.Context, time.Duration) (map[string]bool, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busyCall++
	return f.busy, f.stuck, f.busyErr
}

func (f *fakeRepo) ListGPUInstances(context.Context) ([]store.GPUInstance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listed != nil {
		select {
		case f.listed <- struct{}{}:
		default:
		}
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.instances, nil
}

func (f *fakeRepo) GetSetting(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.settingErr != nil {
		return "", f.settingErr
	}
	v, ok := f.settings[key]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func (f *fakeRepo) DestroyGPUInstance(_ context.Context, g store.GPUInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyCall = append(f.destroyCall, g.Label)
	return f.destroyErr[g.Label]
}

func (f *fakeRepo) MarkGPUInstanceDestroyed(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markCalls = append(f.markCalls, id)
	return f.markErr
}

func captureLogs() (*[]string, func(string, ...any)) {
	var logs []string
	return &logs, func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
}

func TestWatchTickAppliesOnceWhenGPUNodeAppears(t *testing.T) {
	repo := &fakeRepo{nodes: []repositories.Node{{GPU: false}}}
	logs, logf := captureLogs()
	svc := NewService(Dependencies{Repository: repo, Namespace: "luncur-system", Logf: logf})

	svc.Tick(context.Background())
	if repo.renderCall != 0 || repo.applyCalls != 0 {
		t.Fatalf("rendered/applied without GPU node: render=%d apply=%d", repo.renderCall, repo.applyCalls)
	}

	repo.nodes = []repositories.Node{{GPU: false}, {GPU: true}}
	svc.Tick(context.Background())
	if repo.applyCalls != 1 || repo.applyNS != "luncur-system" {
		t.Fatalf("applyCalls=%d ns=%q, want 1 luncur-system", repo.applyCalls, repo.applyNS)
	}
	if want := []string{"gpu node detected: applied nvidia RuntimeClass + device plugin DaemonSet"}; !reflect.DeepEqual(*logs, want) {
		t.Fatalf("logs = %v, want %v", *logs, want)
	}

	svc.Tick(context.Background())
	if repo.applyCalls != 1 {
		t.Fatalf("applied %d times after ensured, want 1", repo.applyCalls)
	}
}

func TestWatchTickContinuesPastErrors(t *testing.T) {
	repo := &fakeRepo{
		nodes:     []repositories.Node{{GPU: true}},
		renderErr: errors.New("bad template"),
	}
	logs, logf := captureLogs()
	svc := NewService(Dependencies{Repository: repo, Namespace: "luncur-system", Logf: logf})

	svc.Tick(context.Background())
	repo.renderErr = nil
	repo.applyErr = errors.New("api down")
	svc.Tick(context.Background())
	repo.applyErr = nil
	svc.Tick(context.Background())

	want := []string{
		"render gpu objects: bad template",
		"apply gpu device plugin: api down",
		"gpu node detected: applied nvidia RuntimeClass + device plugin DaemonSet",
	}
	if !reflect.DeepEqual(*logs, want) {
		t.Fatalf("logs = %v, want %v", *logs, want)
	}
}

func TestWatchTickSilentlyContinuesOnListError(t *testing.T) {
	repo := &fakeRepo{nodesErr: errors.New("kube down")}
	logs, logf := captureLogs()
	svc := NewService(Dependencies{Repository: repo, Logf: logf})
	svc.Tick(context.Background())
	if len(*logs) != 0 || repo.renderCall != 0 {
		t.Fatalf("logs=%v render=%d, want silent no-op", *logs, repo.renderCall)
	}
}

func TestWatchLoopTicksUntilCancelled(t *testing.T) {
	repo := &fakeRepo{
		nodes:   []repositories.Node{{GPU: true}},
		applied: make(chan struct{}, 1),
	}
	svc := NewService(Dependencies{Repository: repo, Interval: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.Watch(ctx)
		close(done)
	}()
	select {
	case <-repo.applied:
	case <-time.After(time.Second):
		t.Fatal("watch loop did not tick")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watch loop did not stop on cancel")
	}
}

func TestWatchNilAndUnavailablePaths(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	NewService(Dependencies{}).Watch(ctx)
	NewService(Dependencies{}).Tick(ctx)

	repo := &fakeRepo{nodes: []repositories.Node{{GPU: true}}}
	svc := NewService(Dependencies{Repository: repo, KubeAvailable: func() bool { return false }})
	svc.Watch(ctx)
	svc.Tick(ctx)
	if repo.listCalls != 0 {
		t.Fatalf("listCalls = %d, want 0 when kube unavailable", repo.listCalls)
	}
}

func TestIdleTickDisabledAndUnavailableResetState(t *testing.T) {
	repo := &fakeRepo{settings: map[string]string{IdleMinutesSetting: "0"}}
	svc := NewService(Dependencies{Repository: repo})
	svc.idleSince = map[string]time.Time{"gpu-1": time.Now()}
	svc.IdleTick(context.Background())
	if svc.idleSince != nil || repo.busyCall != 0 {
		t.Fatalf("idleSince=%v busyCall=%d, want reset and skipped", svc.idleSince, repo.busyCall)
	}

	repo.settings[IdleMinutesSetting] = "5"
	svc = NewService(Dependencies{Repository: repo, KubeAvailable: func() bool { return false }})
	svc.idleSince = map[string]time.Time{"gpu-1": time.Now()}
	svc.IdleTick(context.Background())
	if svc.idleSince != nil || repo.busyCall != 0 {
		t.Fatalf("idleSince=%v busyCall=%d, want reset when kube unavailable", svc.idleSince, repo.busyCall)
	}

	// Nil repository must also be a safe no-op.
	NewService(Dependencies{}).IdleTick(context.Background())
}

func TestIdleTickContinuesPastListAndBusyErrors(t *testing.T) {
	repo := &fakeRepo{
		settings:  map[string]string{IdleMinutesSetting: "5"},
		instances: []store.GPUInstance{{ID: 1, Label: "gpu-1", Status: "active"}},
		listErr:   errors.New("db down"),
	}
	logs, logf := captureLogs()
	svc := NewService(Dependencies{Repository: repo, Logf: logf})
	svc.IdleTick(context.Background())
	if len(*logs) != 0 || repo.busyCall != 0 {
		t.Fatalf("logs=%v busyCall=%d, want silent list-error continue", *logs, repo.busyCall)
	}

	repo.listErr = nil
	repo.busyErr = errors.New("kube timeout")
	svc.IdleTick(context.Background())
	if want := []string{"gpu idle check: kube timeout"}; !reflect.DeepEqual(*logs, want) {
		t.Fatalf("logs = %v, want %v", *logs, want)
	}
	if len(repo.destroyCall) != 0 {
		t.Fatalf("destroyCall = %v, want none", repo.destroyCall)
	}
}

func TestIdleTickDestroysAfterWindowAndContinuesPastErrors(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repo := &fakeRepo{
		settings: map[string]string{IdleMinutesSetting: "5"},
		instances: []store.GPUInstance{
			{ID: 1, Label: "gpu-1", Status: "active"},
			{ID: 2, Label: "gpu-2", Status: "active"},
		},
		destroyErr: map[string]error{"gpu-1": errors.New("provider down")},
		markErr:    errors.New("mark failed"),
	}
	logs, logf := captureLogs()
	svc := NewService(Dependencies{
		Repository:   repo,
		Logf:         logf,
		Now:          func() time.Time { return now },
		PendingGrace: func() time.Duration { return 3 * time.Minute },
	})

	svc.IdleTick(context.Background())
	if len(repo.destroyCall) != 0 || len(svc.idleSince) != 2 {
		t.Fatalf("first tick destroy=%v idleSince=%v, want clocks only", repo.destroyCall, svc.idleSince)
	}

	now = now.Add(5 * time.Minute)
	svc.IdleTick(context.Background())
	if want := []string{"gpu-1", "gpu-2"}; !reflect.DeepEqual(repo.destroyCall, want) {
		t.Fatalf("destroyCall = %v, want %v", repo.destroyCall, want)
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0] != 2 {
		t.Fatalf("markCalls = %v, want [2]", repo.markCalls)
	}
	wantLogs := []string{
		"gpu idle destroy gpu-1: provider down",
		"gpu idle mark gpu-2: mark failed",
		"gpu idle: destroyed gpu-2 after 5m without GPU pods",
	}
	if !reflect.DeepEqual(*logs, wantLogs) {
		t.Fatalf("logs = %v, want %v", *logs, wantLogs)
	}

	repo.destroyErr = nil
	repo.markErr = nil
	*logs = nil
	svc.IdleTick(context.Background())
	if want := []string{"gpu-1", "gpu-2", "gpu-1", "gpu-2"}; !reflect.DeepEqual(repo.destroyCall, want) {
		t.Fatalf("destroyCall = %v, want %v", repo.destroyCall, want)
	}
	wantLogs = []string{
		"gpu idle: destroyed gpu-1 after 5m without GPU pods",
		"gpu idle: destroyed gpu-2 after 5m without GPU pods",
	}
	if !reflect.DeepEqual(*logs, wantLogs) {
		t.Fatalf("logs = %v, want %v", *logs, wantLogs)
	}
}

type stuckNotice struct {
	name  string
	grace time.Duration
}

func TestIdleTickStuckPodsNotifyOnceAndReArm(t *testing.T) {
	repo := &fakeRepo{
		settings:  map[string]string{IdleMinutesSetting: "5"},
		instances: []store.GPUInstance{{ID: 1, Label: "gpu-1", Status: "active"}},
		stuck:     []string{"default/gpu-stuck"},
	}
	var notices []stuckNotice
	svc := NewService(Dependencies{
		Repository:   repo,
		PendingGrace: func() time.Duration { return 3 * time.Minute },
		NotifyStuck: func(name string, grace time.Duration) {
			notices = append(notices, stuckNotice{name: name, grace: grace})
		},
	})
	svc.IdleTick(context.Background())
	svc.IdleTick(context.Background())
	if want := []stuckNotice{{"default/gpu-stuck", 3 * time.Minute}}; !reflect.DeepEqual(notices, want) {
		t.Fatalf("notices = %+v, want %+v", notices, want)
	}
	repo.stuck = nil
	svc.IdleTick(context.Background())
	repo.stuck = []string{"default/gpu-stuck"}
	svc.IdleTick(context.Background())
	if len(notices) != 2 {
		t.Fatalf("notices = %+v, want re-armed second notice", notices)
	}
}

func TestIdleTickPendingPodFreezesAndBusyResetsClock(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repo := &fakeRepo{
		settings:  map[string]string{IdleMinutesSetting: "5"},
		instances: []store.GPUInstance{{ID: 1, Label: "gpu-1", Status: "active"}},
		busy:      map[string]bool{"": true},
	}
	svc := NewService(Dependencies{Repository: repo, Now: func() time.Time { return now }})
	svc.idleSince = map[string]time.Time{"gpu-1": now.Add(-time.Hour)}
	svc.IdleTick(context.Background())
	if len(repo.destroyCall) != 0 || !svc.idleSince["gpu-1"].Equal(now.Add(-time.Hour)) {
		t.Fatalf("pending pod destroyed=%v idleSince=%v, want frozen", repo.destroyCall, svc.idleSince)
	}

	repo.busy = map[string]bool{"gpu-1": true}
	svc.IdleTick(context.Background())
	if len(svc.idleSince) != 0 {
		t.Fatalf("idleSince = %v, want cleared for busy node", svc.idleSince)
	}
}

func TestIdleLoopTicksUntilCancelled(t *testing.T) {
	repo := &fakeRepo{
		settings: map[string]string{IdleMinutesSetting: "5"},
		listed:   make(chan struct{}, 1),
	}
	svc := NewService(Dependencies{Repository: repo, IdleInterval: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.IdleLoop(ctx)
		close(done)
	}()
	select {
	case <-repo.listed:
	case <-time.After(time.Second):
		t.Fatal("idle loop did not tick")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("idle loop did not stop on cancel")
	}
}

func TestDecideIdleDestroysWindowBoundary(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	window := 5 * time.Minute
	instances := []store.GPUInstance{
		{Label: "idle-long", Status: "active"},
		{Label: "idle-short", Status: "active"},
		{Label: "busy", Status: "active"},
		{Label: "gone", Status: "destroyed"},
	}
	idleSince := map[string]time.Time{
		"idle-long":  now.Add(-2 * window),
		"idle-short": now.Add(-window),
		"busy":       now.Add(-2 * window),
	}
	destroy, next := DecideIdleDestroys(instances, map[string]bool{"busy": true}, idleSince, now, window)
	if want := []string{"idle-long", "idle-short"}; !reflect.DeepEqual(destroy, want) {
		t.Fatalf("destroy = %v, want %v", destroy, want)
	}
	if _, ok := next["busy"]; ok {
		t.Fatalf("next = %v, busy should be cleared", next)
	}
	if _, ok := next["gone"]; ok {
		t.Fatalf("next = %v, destroyed instance should be ignored", next)
	}
	if !next["idle-short"].Equal(idleSince["idle-short"]) {
		t.Fatalf("next[idle-short] = %v, want carried forward", next["idle-short"])
	}
}
