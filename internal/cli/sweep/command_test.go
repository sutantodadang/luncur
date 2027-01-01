package sweep

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/client"
)

type fakeService struct {
	project, app, id              string
	paramsPath, metric, direction string
	maxTrials, parallel, nodes    int
	earlyStop                     bool
	framework                     string
	info                          client.SweepInfo
	sweeps                        []client.SweepInfo
	err                           error
	startCalled                   bool
	listCalled                    bool
	statusCalled                  bool
	stopCalled                    bool
}

func (f *fakeService) Start(project, app, paramsPath, metric, direction string, maxTrials, parallel int, earlyStop bool, nodes int, framework string) (client.SweepInfo, error) {
	f.startCalled = true
	f.project, f.app, f.paramsPath = project, app, paramsPath
	f.metric, f.direction = metric, direction
	f.maxTrials, f.parallel, f.earlyStop = maxTrials, parallel, earlyStop
	f.nodes, f.framework = nodes, framework
	return f.info, f.err
}

func (f *fakeService) List(project, app string) ([]client.SweepInfo, error) {
	f.listCalled = true
	f.project, f.app = project, app
	return f.sweeps, f.err
}

func (f *fakeService) Status(project, app, id string) (client.SweepInfo, error) {
	f.statusCalled = true
	f.project, f.app, f.id = project, app, id
	return f.info, f.err
}

func (f *fakeService) Stop(project, app, id string) (client.SweepInfo, error) {
	f.stopCalled = true
	f.project, f.app, f.id = project, app, id
	return f.info, f.err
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

func TestCommandStartPassesFlagsAndPrintsTrials(t *testing.T) {
	svc := &fakeService{info: client.SweepInfo{
		ID: "sw1", Parallel: 3,
		Trials: []client.SweepTrialInfo{{ID: "tr1"}, {ID: "tr2"}},
	}}
	out, err := execCommand(svc, "start", "train", "--project", "ml", "--params", "p.yaml",
		"--metric", "val_loss", "--direction", "max", "--max-trials", "12",
		"--parallel", "3", "--nodes", "2", "--framework", "torchrun", "--early-stop")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.startCalled || svc.project != "ml" || svc.app != "train" || svc.paramsPath != "p.yaml" {
		t.Fatalf("call = start=%v %s/%s/%s", svc.startCalled, svc.project, svc.app, svc.paramsPath)
	}
	if svc.metric != "val_loss" || svc.direction != "max" || svc.maxTrials != 12 || svc.parallel != 3 || svc.nodes != 2 || svc.framework != "torchrun" || !svc.earlyStop {
		t.Fatalf("args = %+v", svc)
	}
	want := "sweep sw1 started: 2 trials (parallel 3)\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandStartDefaultsAndTruncationWarning(t *testing.T) {
	svc := &fakeService{info: client.SweepInfo{ID: "sw1", Parallel: 2, MaxTrials: 20, Truncated: true}}
	out, err := execCommand(svc, "start", "train", "--project", "ml", "--params", "p.yaml", "--metric", "val_loss")
	if err != nil {
		t.Fatal(err)
	}
	if svc.direction != "min" || svc.maxTrials != 20 || svc.parallel != 2 || svc.nodes != 0 || svc.framework != "" || svc.earlyStop {
		t.Fatalf("defaults = %+v", svc)
	}
	want := "sweep sw1 started: 0 trials (parallel 2)\nwarning: param space truncated to 20 trials (--max-trials)\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandLsPrintsHeaderAndRows(t *testing.T) {
	best := 0.42
	svc := &fakeService{sweeps: []client.SweepInfo{
		{ID: "sw1", Status: "done", Metric: "val_loss", Counts: map[string]int{"done": 3, "pruned": 1}, BestValue: &best},
		{ID: "sw2", Status: "running", Metric: "acc", Counts: map[string]int{"pending": 2, "running": 1}},
	}}
	out, err := execCommand(svc, "ls", "train", "--project", "ml")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.listCalled || svc.project != "ml" || svc.app != "train" {
		t.Fatalf("call = list=%v %s/%s", svc.listCalled, svc.project, svc.app)
	}
	want := "ID\tSTATUS\tMETRIC\tDONE/TOTAL\tBEST\n" +
		"sw1\tdone\tval_loss\t3/4\t0.42\n" +
		"sw2\trunning\tacc\t0/3\t-\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandStatusPrintsWarningTrialsAndBest(t *testing.T) {
	val := 0.1
	svc := &fakeService{info: client.SweepInfo{
		ID: "sw1", Status: "running", Metric: "val_loss", Direction: "min",
		Warning: "pruned slow trials", BestTrialID: "tr2", BestValue: &val,
		Trials: []client.SweepTrialInfo{
			{ID: "tr1", State: "done", Params: map[string]string{"lr": "0.2", "bs": "16"}, MetricValue: &val},
			{ID: "tr2", State: "pending"},
		},
	}}
	out, err := execCommand(svc, "status", "sw1", "--project", "ml", "--app", "train")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.statusCalled || svc.project != "ml" || svc.app != "train" || svc.id != "sw1" {
		t.Fatalf("call = status=%v %s/%s/%s", svc.statusCalled, svc.project, svc.app, svc.id)
	}
	want := "sweep sw1: running (metric val_loss, direction min)\n" +
		"warning: pruned slow trials\n" +
		"TRIAL\tSTATE\tMETRIC\tPARAMS\n" +
		"tr1\tdone\t0.1\tbs=16 lr=0.2\n" +
		"tr2\tpending\t-\t-\n" +
		"best: trial tr2 (val_loss=0.1)\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandStatusOmitsBestWithoutTrialID(t *testing.T) {
	svc := &fakeService{info: client.SweepInfo{ID: "sw1", Status: "running", Metric: "acc", Direction: "max"}}
	out, err := execCommand(svc, "status", "sw1", "--project", "ml", "--app", "train")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "best:") || strings.Contains(out, "warning:") {
		t.Fatalf("output = %q", out)
	}
}

func TestCommandStopPrintsResult(t *testing.T) {
	svc := &fakeService{info: client.SweepInfo{ID: "sw1", Status: "stopped"}}
	out, err := execCommand(svc, "stop", "sw1", "--project", "ml", "--app", "train")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.stopCalled || svc.project != "ml" || svc.app != "train" || svc.id != "sw1" {
		t.Fatalf("call = stop=%v %s/%s/%s", svc.stopCalled, svc.project, svc.app, svc.id)
	}
	want := "sweep sw1: stopped\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandPropagatesServiceErrors(t *testing.T) {
	wantErr := errors.New("api down")
	for _, args := range [][]string{
		{"start", "train", "--project", "ml", "--params", "p.yaml", "--metric", "val_loss"},
		{"ls", "train", "--project", "ml"},
		{"status", "sw1", "--project", "ml", "--app", "train"},
		{"stop", "sw1", "--project", "ml", "--app", "train"},
	} {
		svc := &fakeService{err: wantErr}
		if _, err := execCommand(svc, args...); !errors.Is(err, wantErr) {
			t.Fatalf("%v: err = %v, want %v", args, err, wantErr)
		}
	}
}

func TestCommandRequiresFlagsAndArgs(t *testing.T) {
	for _, args := range [][]string{
		{"start", "train", "--params", "p.yaml", "--metric", "val_loss"},
		{"start", "train", "--project", "ml", "--metric", "val_loss"},
		{"start", "train", "--project", "ml", "--params", "p.yaml"},
		{"ls", "train"},
		{"status", "sw1", "--project", "ml"},
		{"status", "sw1", "--app", "train"},
		{"stop", "sw1", "--project", "ml"},
		{"stop", "sw1", "--app", "train"},
		{"start", "--project", "ml", "--params", "p.yaml", "--metric", "val_loss"},
		{"ls", "--project", "ml"},
		{"ls", "train", "extra", "--project", "ml"},
		{"status", "--project", "ml", "--app", "train"},
		{"stop", "--project", "ml", "--app", "train"},
	} {
		svc := &fakeService{}
		if _, err := execCommand(svc, args...); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}
