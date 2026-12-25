package memory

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

// stdRun returns scripted outputs: MemTotal 16 GiB, MemAvailable 8 GiB (50%
// used), oom_kill 3 before the stress and 5 after it, stress-ng 0.18.07.
func stdRun() func(argv []string) (node.Result, error) {
	oomCalls := 0
	return func(argv []string) (node.Result, error) {
		cmd := strings.Join(argv, " ")
		switch {
		case strings.Contains(cmd, "oom_kill"):
			oomCalls++
			if oomCalls == 1 {
				return node.Result{Stdout: "3\n"}, nil
			}
			return node.Result{Stdout: "5\n"}, nil
		case strings.Contains(cmd, "MemAvailable"):
			return node.Result{Stdout: "MemTotal:       16777216 kB\nMemAvailable:    8388608 kB\n"}, nil
		case strings.Contains(cmd, "MemTotal"):
			return node.Result{Stdout: "MemTotal:       16777216 kB\n"}, nil
		case strings.Contains(cmd, "stress-ng --version"):
			return node.Result{Stdout: "stress-ng 0.18.07\nAMD EPYC 9554 64-Core Processor\n"}, nil
		}
		return node.Result{}, nil
	}
}

func TestCollectMetrics(t *testing.T) {
	f := &fakeExec{
		runFn:    stdRun(),
		lines:    []string{"stress-ng: info: successful run completed in 60s"},
		exitCode: 0,
		duration: time.Minute,
	}
	d, err := fakeRun(t, f, nil, time.Hour)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := strings.Join(f.startArgv, " "); got != "stress-ng --vm 16 --vm-bytes 966367641B --vm-keep --vm-method all --metrics-brief --timeout 3600s" {
		t.Fatalf("argv = %v", got)
	}
	if !f.startOpts.Sudo {
		t.Fatal("stress-ng must run with sudo")
	}
	want := map[string]float64{
		"exit_code": 0, "compute_errors": 0, "peak_mem_percent": 50, "memory_used_percent": 50,
		"oom_events": 2, "workers": 16, "target_percent": 90, "duration_sec": 60,
	}
	for k, v := range want {
		if d.Metrics[k] != v {
			t.Errorf("metric %s = %v, want %v", k, d.Metrics[k], v)
		}
	}
	if d.Labels["stress_ng_version"] != "stress-ng 0.18.07" || d.Labels["cpu_model"] != "AMD EPYC 9554 64-Core Processor" || d.Labels["mem_total_kb"] != "16777216" {
		t.Errorf("labels = %v", d.Labels)
	}
	if !strings.Contains(d.Evidence, "peak_mem_percent: 50.0") || !strings.Contains(d.Evidence, "oom_events: 2") {
		t.Errorf("evidence: %s", d.Evidence)
	}
}

func TestCollectOptions(t *testing.T) {
	f := &fakeExec{runFn: stdRun(), exitCode: 0}
	d, err := fakeRun(t, f, map[string]any{"workers": 4, "targetPercent": 50, "method": "walk-1"}, 90*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// 16 GiB * 50% / 4 workers = 2 GiB per worker.
	if got := strings.Join(f.startArgv, " "); got != "stress-ng --vm 4 --vm-bytes 2147483648B --vm-keep --vm-method walk-1 --metrics-brief --timeout 90s" {
		t.Fatalf("argv = %v", got)
	}
	if d.Metrics["workers"] != 4 || d.Metrics["target_percent"] != 50 {
		t.Errorf("workers=%v target=%v", d.Metrics["workers"], d.Metrics["target_percent"])
	}
}

func TestCollectErrorsAndFailures(t *testing.T) {
	f := &fakeExec{runFn: stdRun(), exitCode: 1, lines: []string{"stress-ng: fail: out of memory"}}
	d, err := fakeRun(t, f, nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if d.Metrics["compute_errors"] != 1 || d.Metrics["exit_code"] != 1 {
		t.Fatalf("compute_errors=%v exit_code=%v", d.Metrics["compute_errors"], d.Metrics["exit_code"])
	}

	f2 := &fakeExec{runFn: stdRun(), startErr: errors.New("boom")}
	if _, err := fakeRun(t, f2, nil, time.Minute); err == nil || !strings.Contains(err.Error(), "start stress-ng") {
		t.Fatalf("expected start error, got %v", err)
	}

	f3 := &fakeExec{runFn: func(argv []string) (node.Result, error) {
		return node.Result{Stdout: "garbage\n"}, nil
	}}
	if _, err := fakeRun(t, f3, nil, time.Minute); err == nil || !strings.Contains(err.Error(), "MemTotal") {
		t.Fatalf("expected MemTotal error, got %v", err)
	}
}

func TestDescribe(t *testing.T) {
	p := New().(*Plugin)
	got := p.Describe(nil, 0)
	want := "stress-ng --vm 16 --vm-bytes 90% of MemTotal across workers --vm-keep --vm-method all --metrics-brief --timeout 1h"
	if got != want {
		t.Errorf("Describe = %q, want %q", got, want)
	}
	got = p.Describe(map[string]any{"workers": 4, "targetPercent": 50, "method": "walk-1"}, 2*time.Hour)
	want = "stress-ng --vm 4 --vm-bytes 50% of MemTotal across workers --vm-keep --vm-method walk-1 --metrics-brief --timeout 2h"
	if got != want {
		t.Errorf("Describe = %q, want %q", got, want)
	}
}

func TestDefaultCriteria(t *testing.T) {
	p := New().(*Plugin)
	cc := p.DefaultCriteria().Spec.Checks["memory"]
	if len(cc.Rules) != 4 || cc.Missing != criteria.MissingError {
		t.Fatalf("unexpected default criteria: %+v", cc)
	}
	healthy := map[string]float64{"compute_errors": 0, "oom_events": 0, "exit_code": 0, "peak_mem_percent": 90}
	for _, e := range criteria.Evaluate(healthy, cc, "plugin") {
		if !e.Matched {
			t.Errorf("healthy metric did not match rule: %+v", e)
		}
	}
	var bad []criteria.Evaluation
	for _, e := range criteria.Evaluate(map[string]float64{"compute_errors": 0, "oom_events": 0, "exit_code": 0, "peak_mem_percent": 80}, cc, "plugin") {
		if !e.Matched && e.Severity == criteria.SeverityFail {
			bad = append(bad, e)
		}
	}
	if len(bad) != 1 || bad[0].Metric != "peak_mem_percent" {
		t.Fatalf("expected only peak_mem_percent to fail, got %+v", bad)
	}
}

func TestHelpers(t *testing.T) {
	if v, ok := parseKB("MemTotal: 16777216 kB"); !ok || v != 16777216 {
		t.Errorf("parseKB = %v %v", v, ok)
	}
	if _, ok := parseKB("x"); ok {
		t.Error("parseKB short line must fail")
	}
	if _, ok := parseKB("MemTotal: abc kB"); ok {
		t.Error("parseKB non-numeric must fail")
	}
	if floatOpt(map[string]any{"a": "12.5"}, "a", 0) != 12.5 || floatOpt(map[string]any{"a": 3}, "a", 0) != 3 || floatOpt(nil, "a", 1) != 1 {
		t.Error("floatOpt")
	}
	if intOpt(map[string]any{"a": "7"}, "a", 0) != 7 || intOpt(nil, "a", 5) != 5 {
		t.Error("intOpt")
	}
	if strOpt(map[string]any{"a": "x"}, "a", "d") != "x" || strOpt(map[string]any{"a": ""}, "a", "d") != "d" {
		t.Error("strOpt")
	}
	if round1(50.04) != 50 || round1(50.06) != 50.1 {
		t.Error("round1")
	}
	if tail("a\nb\nc", 2) != "b\nc" || splitLines(" a \n\n b\n")[1] != "b" {
		t.Error("tail/splitLines")
	}
	if scenarioDur(0) != "1h" || scenarioDur(90*time.Second) != "1m30s" {
		t.Error("scenarioDur")
	}
}
