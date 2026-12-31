package sweep

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeClient struct {
	project, app, id  string
	paramsYAML        string
	metric, direction string
	maxTrials         int
	parallel          int
	earlyStop         bool
	nodes             int
	framework         string
	info              client.SweepInfo
	sweeps            []client.SweepInfo
	err               error
	startCalled       bool
	listCalled        bool
	getCalled         bool
	stopCalled        bool
}

func (f *fakeClient) StartSweep(project, app, paramsYAML, metric, direction string, maxTrials, parallel int, earlyStop bool, nodes int, framework string) (client.SweepInfo, error) {
	f.startCalled = true
	f.project, f.app, f.paramsYAML = project, app, paramsYAML
	f.metric, f.direction = metric, direction
	f.maxTrials, f.parallel, f.earlyStop = maxTrials, parallel, earlyStop
	f.nodes, f.framework = nodes, framework
	return f.info, f.err
}

func (f *fakeClient) ListSweeps(project, app string) ([]client.SweepInfo, error) {
	f.listCalled = true
	f.project, f.app = project, app
	return f.sweeps, f.err
}

func (f *fakeClient) GetSweep(project, app, id string) (client.SweepInfo, error) {
	f.getCalled = true
	f.project, f.app, f.id = project, app, id
	return f.info, f.err
}

func (f *fakeClient) StopSweep(project, app, id string) (client.SweepInfo, error) {
	f.stopCalled = true
	f.project, f.app, f.id = project, app, id
	return f.info, f.err
}

func writeParams(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "params.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServiceStartReadsParamsAndCallsClient(t *testing.T) {
	yaml := "lr: [0.1, 0.2]\n"
	paramsPath := writeParams(t, yaml)
	fc := &fakeClient{info: client.SweepInfo{ID: "sw1", Parallel: 3}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Start("ml", "train", paramsPath, "val_loss", "max", 12, 3, true, 2, "torchrun")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.info) {
		t.Fatalf("info = %+v", got)
	}
	if !fc.startCalled || fc.project != "ml" || fc.app != "train" || fc.paramsYAML != yaml {
		t.Fatalf("call = start=%v %s/%s yaml=%q", fc.startCalled, fc.project, fc.app, fc.paramsYAML)
	}
	if fc.metric != "val_loss" || fc.direction != "max" || fc.maxTrials != 12 || fc.parallel != 3 || !fc.earlyStop || fc.nodes != 2 || fc.framework != "torchrun" {
		t.Fatalf("args = %s/%s/%d/%d/%v/%d/%s", fc.metric, fc.direction, fc.maxTrials, fc.parallel, fc.earlyStop, fc.nodes, fc.framework)
	}
}

func TestServiceStartMissingParamsFailsBeforeClient(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.yaml")
	clientCalled := false
	svc := NewService(func() (Client, error) { clientCalled = true; return &fakeClient{}, nil })
	_, err := svc.Start("ml", "train", missing, "val_loss", "min", 20, 2, false, 0, "")
	if err == nil || !strings.Contains(err.Error(), "read "+missing) {
		t.Fatalf("err = %v", err)
	}
	if clientCalled {
		t.Fatal("client must not be requested when params file cannot be read")
	}
}

func TestServiceListGetsSweeps(t *testing.T) {
	fc := &fakeClient{sweeps: []client.SweepInfo{{ID: "sw1", Status: "done"}, {ID: "sw2", Status: "running"}}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.List("ml", "train")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.sweeps) {
		t.Fatalf("sweeps = %+v", got)
	}
	if !fc.listCalled || fc.project != "ml" || fc.app != "train" {
		t.Fatalf("call = list=%v %s/%s", fc.listCalled, fc.project, fc.app)
	}
}

func TestServiceStatusGetsSweepByID(t *testing.T) {
	fc := &fakeClient{info: client.SweepInfo{ID: "sw1", Status: "running"}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Status("ml", "train", "sw1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.info) {
		t.Fatalf("info = %+v", got)
	}
	if !fc.getCalled || fc.project != "ml" || fc.app != "train" || fc.id != "sw1" {
		t.Fatalf("call = get=%v %s/%s/%s", fc.getCalled, fc.project, fc.app, fc.id)
	}
}

func TestServiceStopStopsSweepByID(t *testing.T) {
	fc := &fakeClient{info: client.SweepInfo{ID: "sw1", Status: "stopped"}}
	svc := NewService(func() (Client, error) { return fc, nil })
	got, err := svc.Stop("ml", "train", "sw1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fc.info) {
		t.Fatalf("info = %+v", got)
	}
	if !fc.stopCalled || fc.project != "ml" || fc.app != "train" || fc.id != "sw1" {
		t.Fatalf("call = stop=%v %s/%s/%s", fc.stopCalled, fc.project, fc.app, fc.id)
	}
}

func TestServiceClientErrorStopsBeforeAPI(t *testing.T) {
	wantErr := errors.New("not logged in")
	paramsPath := writeParams(t, "lr: [0.1]\n")
	fc := &fakeClient{}
	svc := NewService(func() (Client, error) { return nil, wantErr })
	if _, err := svc.Start("ml", "train", paramsPath, "val_loss", "min", 20, 2, false, 0, ""); !errors.Is(err, wantErr) {
		t.Fatalf("start err = %v", err)
	}
	if _, err := svc.List("ml", "train"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Status("ml", "train", "sw1"); !errors.Is(err, wantErr) {
		t.Fatalf("status err = %v", err)
	}
	if _, err := svc.Stop("ml", "train", "sw1"); !errors.Is(err, wantErr) {
		t.Fatalf("stop err = %v", err)
	}
	if fc.startCalled || fc.listCalled || fc.getCalled || fc.stopCalled {
		t.Fatal("API must not be called without a client")
	}
}

func TestServicePropagatesAPIError(t *testing.T) {
	wantErr := errors.New("api down")
	paramsPath := writeParams(t, "lr: [0.1]\n")
	fc := &fakeClient{err: wantErr}
	svc := NewService(func() (Client, error) { return fc, nil })
	if _, err := svc.Start("ml", "train", paramsPath, "val_loss", "min", 20, 2, false, 0, ""); !errors.Is(err, wantErr) {
		t.Fatalf("start err = %v", err)
	}
	if _, err := svc.List("ml", "train"); !errors.Is(err, wantErr) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Status("ml", "train", "sw1"); !errors.Is(err, wantErr) {
		t.Fatalf("status err = %v", err)
	}
	if _, err := svc.Stop("ml", "train", "sw1"); !errors.Is(err, wantErr) {
		t.Fatalf("stop err = %v", err)
	}
}
