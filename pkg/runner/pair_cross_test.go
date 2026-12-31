package runner

import (
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
)

type perNICExec struct {
	speeds map[string]string
	calls  []string
}

func (e *perNICExec) Name() string { return "per-nic" }
func (e *perNICExec) Run(_ context.Context, argv []string, _ node.RunOptions) (node.Result, error) {
	e.calls = append(e.calls, strings.Join(argv, " "))
	if len(argv) >= 2 && argv[0] == "ethtool" {
		if s, ok := e.speeds[argv[1]]; ok {
			return node.Result{ExitCode: 0, Stdout: "Settings for " + argv[1] + ":\n\tSpeed: " + s + "\n"}, nil
		}
	}
	return node.Result{ExitCode: 1, Stderr: "no such device"}, nil
}
func (e *perNICExec) Start(context.Context, []string, node.RunOptions, func(string)) (node.Handle, error) {
	return nil, nil
}
func (e *perNICExec) Copy(context.Context, string, string, fs.FileMode) error { return nil }
func (e *perNICExec) Close() error                                            { return nil }

func TestProbePairSpeedsUsesPerSourceNICAndOverride(t *testing.T) {
	sc := &scenario.Scenario{
		APIVersion: "snc/v1", Kind: "Scenario",
		Metadata: scenario.Metadata{Name: "pair", Version: "1.0.0"},
		Spec: scenario.Spec{
			DefaultProfile: "fast",
			Profiles:       map[string]scenario.ProfileDef{"fast": {DefaultDuration: "2s"}},
			Checks:         []scenario.CheckSpec{{Name: "iperf2", Plugin: "pairprobe"}},
		},
	}
	nodes := []node.Node{
		{Name: "a", Nics: map[string]string{"bond0": "10.0.10.1/24", "eth1.3100": "10.0.30.1/24"}},
		{Name: "b", Nics: map[string]string{"bond0": "10.0.10.2/24", "eth1.3100": "10.0.20.2/24"}},
	}
	crit := criteria.Criteria{APIVersion: "snc/v1", Kind: "Criteria", Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{}}}
	r := newTestRun(sc, crit, nodes, "fast")
	exec := &perNICExec{speeds: map[string]string{"bond0": "10000Mb/s", "eth1.3100": "25000Mb/s", "eth0": "1000Mb/s"}}
	for i := range r.rts {
		r.rts[i].exec = exec
	}
	plan := plugin.PairPlan{
		NICs: []string{"bond0", "eth1.3100"},
		Tests: []plugin.PairTest{
			{NIC: "bond0", Client: "a", Server: "b", ClientNIC: "bond0", ServerNIC: "eth1.3100"},
			{NIC: "eth1.3100", Client: "a", Server: "b", ClientNIC: "bond0", ServerNIC: "eth1.3100", Reverse: true},
			{NIC: "eth1.3100", Client: "a", Server: "b", ClientNIC: "eth1.3100", ServerNIC: "bond0"},
			{NIC: "bond0", Client: "a", Server: "b", ClientNIC: "eth1.3100", ServerNIC: "bond0", Reverse: true},
		},
	}
	speeds := r.probePairSpeeds(context.Background(), plan, nil)
	if speeds["a"]["bond0"].mbps != 10000 || speeds["a"]["eth1.3100"].mbps != 25000 ||
		speeds["b"]["bond0"].mbps != 10000 || speeds["b"]["eth1.3100"].mbps != 25000 {
		t.Fatalf("speeds = %+v", speeds)
	}
	for _, call := range exec.calls {
		if call == "ethtool eth0" {
			t.Fatalf("unused default NIC eth0 probed: %v", exec.calls)
		}
	}
	// A map override is looked up by the source NIC and normalized name.
	override := r.probePairSpeeds(context.Background(), plan, map[string]any{
		"baselineMbps": map[string]any{"bond0": 40000, "eth1.3100@if9": 50000},
	})
	if override["a"]["bond0"].mbps != 40000 || override["a"]["eth1.3100"].mbps != 50000 || override["b"]["bond0"].mbps != 40000 {
		t.Fatalf("override speeds = %+v", override)
	}
}

func TestPairResultFromDataCarriesClientServerNIC(t *testing.T) {
	tst := plugin.PairTest{NIC: "bond0", ClientNIC: "bond0", ServerNIC: "eth1.3100", Client: "a", Server: "b"}
	res := pairResultFromData(tst, plugin.Data{Pairs: []plugin.PairResult{{
		NIC: "bond0", ClientNIC: "bond0", ServerNIC: "eth1.3100", SumMbps: 90000, BaselineMbps: 100000,
		UtilizationPercent: 90, ThresholdPercent: 90, Verdict: plugin.Pass,
	}}}, 90)
	if res.ClientNIC != "bond0" || res.ServerNIC != "eth1.3100" || res.Verdict != plugin.Pass {
		t.Fatalf("result = %+v", res)
	}
	fallback := pairResultFromData(tst, plugin.Data{Pairs: []plugin.PairResult{{SumMbps: 1, BaselineMbps: 1, Verdict: plugin.Pass}}}, 90)
	if fallback.NIC != "bond0" || fallback.ClientNIC != "bond0" || fallback.ServerNIC != "eth1.3100" {
		t.Fatalf("fallback = %+v", fallback)
	}
}
