package cpu

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

type fakeExec struct {
	runFn     func(argv []string) (node.Result, error)
	lines     []string
	exitCode  int
	duration  time.Duration
	startErr  error
	startArgv []string
	startOpts node.RunOptions
}

func (f *fakeExec) Name() string { return "fake" }
func (f *fakeExec) Run(ctx context.Context, argv []string, opts node.RunOptions) (node.Result, error) {
	if f.runFn != nil {
		return f.runFn(argv)
	}
	return node.Result{}, nil
}
func (f *fakeExec) Start(ctx context.Context, argv []string, opts node.RunOptions, onLine func(string)) (node.Handle, error) {
	f.startArgv, f.startOpts = argv, opts
	if f.startErr != nil {
		return nil, f.startErr
	}
	for _, l := range f.lines {
		onLine(l)
	}
	return &fakeHandle{exitCode: f.exitCode, duration: f.duration}, nil
}
func (f *fakeExec) Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error {
	return nil
}
func (f *fakeExec) Close() error { return nil }

type fakeHandle struct {
	exitCode int
	duration time.Duration
}

func (h *fakeHandle) Wait() node.Result {
	return node.Result{ExitCode: h.exitCode, Duration: h.duration}
}
func (h *fakeHandle) Stop() error { return nil }

func fakeRun(t *testing.T, f *fakeExec, opts map[string]any, dur time.Duration) (plugin.Data, error) {
	t.Helper()
	return New().Collect(context.Background(), &plugin.Env{
		Node: node.Node{Name: "n1"}, Exec: f, Duration: dur, Options: opts,
	})
}

// statRun returns /proc/stat samples: first call (initial) is 20% busy,
// subsequent calls (final) give 60% cumulative, so the interval is 50% busy.
func statRun() func(argv []string) (node.Result, error) {
	calls := 0
	return func(argv []string) (node.Result, error) {
		cmd := strings.Join(argv, " ")
		switch {
		case strings.Contains(cmd, "model name"):
			return node.Result{Stdout: "AMD EPYC 9554 64-Core Processor\n64\nstress-ng 0.18.07\n"}, nil
		case strings.Contains(cmd, "/proc/stat"):
			calls++
			if calls == 1 {
				return node.Result{Stdout: "cpu  100 0 100 800 0 0 0 0 0 0\n"}, nil
			}
			return node.Result{Stdout: "cpu  400 0 300 1300 0 0 0 0 0 0\n"}, nil
		case strings.Contains(cmd, "/proc/loadavg"):
			return node.Result{Stdout: "1.50\n"}, nil
		}
		return node.Result{}, nil
	}
}

func TestCollectMetrics(t *testing.T) {
	f := &fakeExec{
		runFn:    statRun(),
		lines:    []string{"stress-ng: info: successful run completed in 1s"},
		exitCode: 0,
		duration: time.Minute,
	}
	d, err := fakeRun(t, f, nil, time.Hour)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := strings.Join(f.startArgv, " "); got != "stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 3600s" {
		t.Fatalf("argv = %v", got)
	}
	if !f.startOpts.Sudo {
		t.Fatal("stress-ng must run with sudo")
	}
	wantMetrics := map[string]float64{
		"exit_code": 0, "compute_errors": 0, "cpu_busy_percent": 50, "load_average": 1.5, "workers": 64, "duration_sec": 60,
	}
	for k, v := range wantMetrics {
		if d.Metrics[k] != v {
			t.Errorf("metric %s = %v, want %v", k, d.Metrics[k], v)
		}
	}
	if d.Labels["cpu_model"] != "AMD EPYC 9554 64-Core Processor" || d.Labels["cpu_cores"] != "64" || d.Labels["stress_ng_version"] != "stress-ng 0.18.07" {
		t.Errorf("labels = %v", d.Labels)
	}
	if !strings.Contains(d.Evidence, "cmd: stress-ng --cpu 0") || !strings.Contains(d.Evidence, "cpu_busy_percent: 50.0") {
		t.Errorf("evidence: %s", d.Evidence)
	}
}

func TestCollectWorkersOverride(t *testing.T) {
	f := &fakeExec{runFn: statRun(), exitCode: 0}
	d, err := fakeRun(t, f, map[string]any{"workers": 4, "method": "fft"}, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.startArgv, " ") != "stress-ng --cpu 4 --cpu-method fft --metrics-brief --timeout 1800s" {
		t.Fatalf("argv = %v", f.startArgv)
	}
	if d.Metrics["workers"] != 4 {
		t.Fatalf("workers = %v", d.Metrics["workers"])
	}
}

func TestCollectErrorsAndFailures(t *testing.T) {
	f := &fakeExec{runFn: statRun(), exitCode: 2, lines: []string{"stress-ng: error: something went wrong", "cannot allocate memory"}}
	d, err := fakeRun(t, f, nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if d.Metrics["compute_errors"] != 2 || d.Metrics["exit_code"] != 2 {
		t.Fatalf("compute_errors=%v exit_code=%v", d.Metrics["compute_errors"], d.Metrics["exit_code"])
	}

	f2 := &fakeExec{runFn: statRun(), exitCode: 1}
	d2, err := fakeRun(t, f2, nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if d2.Metrics["compute_errors"] != 1 {
		t.Fatalf("nonzero exit must bump compute_errors, got %v", d2.Metrics["compute_errors"])
	}

	f3 := &fakeExec{runFn: statRun(), startErr: errors.New("boom")}
	if _, err := fakeRun(t, f3, nil, time.Minute); err == nil || !strings.Contains(err.Error(), "start stress-ng") {
		t.Fatalf("expected start error, got %v", err)
	}
}

func TestDescribe(t *testing.T) {
	p := New().(*Plugin)
	cases := []struct {
		opt  map[string]any
		dur  time.Duration
		want string
	}{
		{nil, 0, "stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 1h"},
		{map[string]any{"workers": 8, "method": "matrix"}, 2 * time.Hour, "stress-ng --cpu 8 --cpu-method matrix --metrics-brief --timeout 2h"},
		{nil, 90 * time.Second, "stress-ng --cpu 0 --cpu-method all --metrics-brief --timeout 1m30s"},
	}
	for _, c := range cases {
		if got := p.Describe(c.opt, c.dur); got != c.want {
			t.Errorf("Describe(%v,%v) = %q, want %q", c.opt, c.dur, got, c.want)
		}
	}
}

func TestDefaultCriteria(t *testing.T) {
	p := New().(*Plugin)
	cc := p.DefaultCriteria().Spec.Checks["cpu"]
	if len(cc.Rules) != 3 || cc.Missing != criteria.MissingError {
		t.Fatalf("unexpected default criteria: %+v", cc)
	}
	// Evaluate through the generic engine: healthy metrics produce no findings.
	evals := criteria.Evaluate(map[string]float64{"compute_errors": 0, "exit_code": 0, "cpu_busy_percent": 99.5}, cc, "plugin")
	var bad []criteria.Evaluation
	for _, e := range evals {
		if !e.Matched {
			bad = append(bad, e)
		}
	}
	if len(bad) != 0 {
		t.Fatalf("healthy metrics produced unmatched rules: %+v", bad)
	}
	evals = criteria.Evaluate(map[string]float64{"compute_errors": 0, "exit_code": 0, "cpu_busy_percent": 60}, cc, "plugin")
	verdict := plugin.Pass
	for _, e := range evals {
		if !e.Matched {
			switch strings.ToUpper(e.Severity) {
			case "FAIL":
				verdict = plugin.Worst(verdict, plugin.Fail)
			case "WARN":
				verdict = plugin.Worst(verdict, plugin.Warn)
			}
		}
	}
	if verdict != plugin.Warn {
		t.Fatalf("low busyness should be WARN, got %v", verdict)
	}
}

func TestHelpers(t *testing.T) {
	if b, ok := busyPercent(statSample{busy: 200, total: 1000}, statSample{busy: 700, total: 2000}); !ok || b != 50 {
		t.Errorf("busyPercent = %v %v", b, ok)
	}
	if _, ok := busyPercent(statSample{total: 1000}, statSample{total: 1000}); ok {
		t.Error("zero delta must be invalid")
	}
	if b, ok := busyPercent(statSample{total: 1000, busy: 100}, statSample{total: 2000, busy: 50}); !ok || b != 0 {
		t.Errorf("negative delta busy must clamp to 0: %v %v", b, ok)
	}
	if b, ok := busyPercent(statSample{}, statSample{busy: 20, total: 10}); !ok || b != 100 {
		t.Errorf("busyness must clamp to 100: %v %v", b, ok)
	}
	if intOpt(map[string]any{"a": "7"}, "a", 0) != 7 || intOpt(map[string]any{"a": 2.9}, "a", 0) != 2 || intOpt(nil, "a", 5) != 5 {
		t.Error("intOpt")
	}
	if strOpt(map[string]any{"a": "x"}, "a", "d") != "x" || strOpt(nil, "a", "d") != "d" || strOpt(map[string]any{"a": ""}, "a", "d") != "d" {
		t.Error("strOpt")
	}
	if round1(50.04) != 50 || round1(50.06) != 50.1 {
		t.Error("round1")
	}
	if tail("a\nb\nc", 2) != "b\nc" {
		t.Error("tail")
	}
	if got := splitLines(" a \n\n b\n"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Error("splitLines")
	}
}
