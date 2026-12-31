package runner

import (
	"context"
	"io/fs"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
)

type fakePairServer struct{}

func (fakePairServer) WaitReady(context.Context) error { return nil }
func (fakePairServer) Stop() error                     { return nil }

type fakePairPlugin struct {
	plugin.Base
	clientCalls atomic.Int32
}

func pairDescriptor() plugin.Descriptor {
	return plugin.Descriptor{
		Name: "pairprobe", Category: "network", Version: "1.0.0",
		Description: "pairwise test plugin", Checks: []string{"iperf2"}, Pairwise: true,
	}
}

func (p *fakePairPlugin) Descriptor() plugin.Descriptor { return pairDescriptor() }

func (p *fakePairPlugin) Collect(context.Context, *plugin.Env) (plugin.Data, error) {
	return plugin.Data{}, nil
}

func (p *fakePairPlugin) PlanPairwise(nodes []plugin.PairNode, options map[string]any, duration time.Duration) (plugin.PairPlan, error) {
	return plugin.BuildFullMeshPlan(nodes, options, duration)
}

func (p *fakePairPlugin) StartPairServer(context.Context, *plugin.Env) (plugin.PairServerHandle, error) {
	return fakePairServer{}, nil
}

func (p *fakePairPlugin) RunPairClient(_ context.Context, _ *plugin.Env, test plugin.PairTest) (plugin.Data, error) {
	p.clientCalls.Add(1)
	util := 95.0
	if test.Reverse {
		util = 85.0
	}
	verdict := plugin.Pass
	note := "within target"
	if util < 90 {
		verdict = plugin.Fail
		note = "below 90% target"
	}
	sum := test.BaselineMbps * util / 100
	from, to := test.Source(), test.Target()
	return plugin.Data{Pairs: []plugin.PairResult{{
		NIC: test.NIC, From: from, To: to, Reverse: test.Reverse,
		Client: test.Client, Server: test.Server,
		SumMbps: sum, BaselineMbps: test.BaselineMbps, UtilizationPercent: util,
		ThresholdPercent: 90, Verdict: verdict, Note: note,
	}}}, nil
}

func (p *fakePairPlugin) Analyze(_ context.Context, data plugin.Data, _ criteria.Criteria) ([]plugin.Finding, error) {
	return plugin.FindingsFromPairs(data.Pairs), nil
}

type fakePairProvider struct{ p plugin.Plugin }

func (f *fakePairProvider) Get(name string) (plugin.Plugin, bool) {
	if name == "pairprobe" {
		return f.p, true
	}
	return nil, false
}
func (f *fakePairProvider) List() []plugin.Descriptor { return []plugin.Descriptor{f.p.Descriptor()} }

type fakePairExec struct {
	speed string
}

func (f *fakePairExec) Name() string { return "fake-pair" }
func (f *fakePairExec) Run(_ context.Context, argv []string, _ node.RunOptions) (node.Result, error) {
	if len(argv) > 0 && argv[0] == "ethtool" {
		return node.Result{ExitCode: 0, Stdout: "Settings for eth0:\n\tSpeed: " + f.speed + "\n"}, nil
	}
	return node.Result{ExitCode: 0}, nil
}
func (f *fakePairExec) Start(context.Context, []string, node.RunOptions, func(string)) (node.Handle, error) {
	return &fakeHandle{}, nil
}
func (f *fakePairExec) Copy(context.Context, string, string, fs.FileMode) error { return nil }
func (f *fakePairExec) Close() error                                            { return nil }

func newPairRun(t *testing.T, speed string) (*run, *fakePairPlugin, *scenario.Scenario) {
	t.Helper()
	sc := &scenario.Scenario{
		APIVersion: "snc/v1", Kind: "Scenario",
		Metadata: scenario.Metadata{Name: "pair", Version: "1.0.0"},
		Spec: scenario.Spec{
			DefaultProfile: "fast",
			Profiles:       map[string]scenario.ProfileDef{"fast": {DefaultDuration: "2s"}},
			Checks: []scenario.CheckSpec{{
				Name: "iperf2", Plugin: "pairprobe",
				Options: map[string]any{
					"nics": map[string]any{
						"ctl": map[string]any{"eth0": "10.0.0.1"},
						"w1":  map[string]any{"eth0": "10.0.0.2"},
					},
					"port": 5001, "streams": 32, "thresholdPercent": 90,
				},
			}},
		},
	}
	nodes := []node.Node{
		{Name: "ctl", Address: "10.0.0.1", Role: node.RoleControl},
		{Name: "w1", Address: "10.0.0.2", Role: node.RoleWorker, User: "root", Port: 22},
	}
	p := &fakePairPlugin{Base: plugin.Base{Desc: pairDescriptor()}}
	crit := criteria.Criteria{APIVersion: "snc/v1", Kind: "Criteria", Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{}}}
	r := newTestRun(sc, crit, nodes, "fast")
	r.opts.Plugins = &fakePairProvider{p: p}
	for i := range r.rts {
		r.rts[i].exec = &fakePairExec{speed: speed}
		r.rts[i].pluginBins = map[string]string{"pairprobe": "/bin/true"}
	}
	return r, p, sc
}

func TestRunPairCheckOrchestrationAndOrdering(t *testing.T) {
	r, p, sc := newPairRun(t, "10000Mb/s")
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Fail {
		t.Fatalf("verdict = %s, want FAIL", v)
	}
	if got := p.clientCalls.Load(); got != 2 {
		t.Errorf("client calls = %d, want 2 (both directions)", got)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("iperf2")]
	if ci.State != "done" || ci.ThresholdPercent != 90 || len(ci.NICs) != 1 || ci.NICs[0] != "eth0" {
		t.Fatalf("check = %+v", ci)
	}
	if len(ci.Pairs) != 2 || ci.Pairs[0].Verdict != "FAIL" || ci.Pairs[1].Verdict != "PASS" {
		t.Fatalf("pairs not sorted by severity: %+v", ci.Pairs)
	}
	if ci.Pairs[0].Reverse && ci.Pairs[0].From == "w1" && ci.Pairs[0].To == "ctl" && ci.Pairs[0].UtilizationPercent == 85 {
		// expected reverse FAIL
	} else {
		t.Errorf("first pair = %+v, want reverse w1→ctl FAIL 85%%", ci.Pairs[0])
	}
	if ci.NodeVerdicts["ctl"] != "PASS" || ci.NodeVerdicts["w1"] != "PASS" {
		t.Errorf("node verdicts = %+v, want all PASS (low bandwidth is a pair failure)", ci.NodeVerdicts)
	}
	for _, p := range ci.Pairs {
		if p.BaselineMbps != 10000 {
			t.Errorf("baseline = %v, want 10000", p.BaselineMbps)
		}
	}
}

func TestRunPairCheckSkipsOnInvalidEthtoolSpeed(t *testing.T) {
	r, p, sc := newPairRun(t, "Unknown!")
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Skip {
		t.Fatalf("verdict = %s, want SKIP", v)
	}
	if got := p.clientCalls.Load(); got != 0 {
		t.Errorf("client calls = %d, want 0 (invalid speed must skip before iperf)", got)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("iperf2")]
	if len(ci.Pairs) != 2 {
		t.Fatalf("pairs = %d, want 2", len(ci.Pairs))
	}
	for _, pair := range ci.Pairs {
		if pair.Verdict != "SKIP" || !strings.Contains(pair.Note, "no valid Speed") {
			t.Errorf("pair = %+v", pair)
		}
	}
}

func TestPairResultFromData(t *testing.T) {
	base := plugin.PairTest{Index: 1, Total: 2, NIC: "eth0", Client: "a", Server: "b", Reverse: true}
	data := plugin.Data{
		Metrics: map[string]float64{"sum_mbps": 8100, "baseline_mbps": 10000, "utilization_percent": 81},
		Pairs:   []plugin.PairResult{{From: "b", To: "a", Reverse: true, SumMbps: 8100, BaselineMbps: 10000, UtilizationPercent: 81, Verdict: plugin.Fail, Note: "below 90% target"}},
	}
	res := pairResultFromData(base, data, 90)
	if res.From != "b" || res.To != "a" || res.Verdict != plugin.Fail || res.UtilizationPercent != 81 || res.Note != "below 90% target" {
		t.Errorf("res = %+v", res)
	}
	// Fallback when a plugin only reports metrics (no Pairs array).
	data2 := plugin.Data{Metrics: map[string]float64{"sum_mbps": 9500, "baseline_mbps": 10000, "utilization_percent": 95}}
	res2 := pairResultFromData(base, data2, 90)
	if res2.Verdict != plugin.Pass || res2.UtilizationPercent != 95 {
		t.Errorf("res2 = %+v", res2)
	}
	if pairSeverityRank("FAIL") >= pairSeverityRank("PASS") {
		t.Error("FAIL must sort before PASS")
	}
}
