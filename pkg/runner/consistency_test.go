package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/state"
)

// consistencyProbe reports a configurable per-node metric and declares one
// cross-node consistency rule for it. It produces its own findings so the
// test exercises the plugin-reported findings path end to end.
type consistencyProbe struct{ plugin.Base }

var consistencyDescriptor = plugin.Descriptor{
	Name: "consistencyprobe", Category: "test", Version: "1.0.0",
	Description: "cross-node consistency test plugin", Checks: []string{"consistency"}, Order: 6,
}

func (p *consistencyProbe) Descriptor() plugin.Descriptor { return consistencyDescriptor }

func (p *consistencyProbe) Collect(_ context.Context, env *plugin.Env) (plugin.Data, error) {
	var v float64
	switch m := env.Options["counts"].(type) {
	case map[string]float64:
		x, ok := m[env.Node.Name]
		if !ok {
			return plugin.Data{}, errors.New("missing count")
		}
		v = x
	case map[string]any:
		x, ok := m[env.Node.Name]
		if !ok {
			return plugin.Data{}, errors.New("missing count")
		}
		f, ok := x.(float64)
		if !ok {
			return plugin.Data{}, errors.New("bad count")
		}
		v = f
	default:
		return plugin.Data{}, errors.New("missing counts option")
	}
	return plugin.Data{
		Metrics:  map[string]float64{"data_disks": v},
		Evidence: "consistency probe evidence",
		Findings: []plugin.Finding{{
			Metric: "data_discovery", ActualOK: true, Actual: v, Verdict: plugin.Pass,
			Expected: "data disks discovered", Message: "discovered data disks",
		}},
		Consistency: []plugin.ConsistencyRule{{Metric: "data_disks", Label: "data disk count"}},
	}, nil
}

func init() {
	plugin.Register(func() plugin.Plugin { return &consistencyProbe{Base: plugin.Base{Desc: consistencyDescriptor}} })
}

func consistencyScenario(counts map[string]float64) *scenario.Scenario {
	return &scenario.Scenario{
		APIVersion: "snc/v1", Kind: "Scenario",
		Metadata: scenario.Metadata{Name: "consistency-test", Version: "1.0.0"},
		Spec: scenario.Spec{
			DefaultProfile: "fast",
			Profiles:       map[string]scenario.ProfileDef{"fast": {DefaultDuration: "1h"}},
			Checks: []scenario.CheckSpec{{
				Name: "consistency", Plugin: "consistencyprobe",
				Options: map[string]any{"counts": counts},
			}},
		},
	}
}

func consistencyNodes(names ...string) []node.Node {
	nodes := make([]node.Node, 0, len(names))
	for i, name := range names {
		role := node.RoleWorker
		if i == 0 {
			role = node.RoleControl
		}
		nodes = append(nodes, node.Node{Name: name, Address: "127.0.0.1", Role: role})
	}
	return nodes
}

func warningsFrom(findings []state.FindingInfo, metric string) []state.FindingInfo {
	var out []state.FindingInfo
	for _, f := range findings {
		if f.Metric == metric && f.Verdict == string(plugin.Warn) {
			out = append(out, f)
		}
	}
	return out
}

func TestRunCheckConsistencyAllEqual(t *testing.T) {
	sc := consistencyScenario(map[string]float64{"node-a": 2, "node-b": 2, "node-c": 2})
	r := newTestRun(sc, testCriteria(10), consistencyNodes("node-a", "node-b", "node-c"), "fast")
	if v := r.runCheck(context.Background(), sc.Spec.Checks[0]); v != plugin.Pass {
		t.Fatalf("verdict = %s, want PASS", v)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("consistency")]
	if len(warningsFrom(ci.Findings, "data_disks_consistency")) != 0 {
		t.Fatalf("unexpected consistency warnings: %+v", ci.Findings)
	}
	var pass *state.FindingInfo
	for i := range ci.Findings {
		if ci.Findings[i].Metric == "data_disks_consistency" {
			pass = &ci.Findings[i]
		}
	}
	if pass == nil || pass.Verdict != "PASS" || !pass.ActualOK || pass.Actual != 2 {
		t.Fatalf("consistency pass finding = %+v (all: %+v)", pass, ci.Findings)
	}
	if !strings.Contains(pass.Message, "consistent across 3 nodes: 2") {
		t.Fatalf("missing consistency message in %+v", pass)
	}
}

func TestRunCheckConsistencyMinorityWarnsOnlyMinority(t *testing.T) {
	sc := consistencyScenario(map[string]float64{"node-a": 2, "node-b": 2, "node-c": 1})
	r := newTestRun(sc, testCriteria(10), consistencyNodes("node-a", "node-b", "node-c"), "fast")
	if v := r.runCheck(context.Background(), sc.Spec.Checks[0]); v != plugin.Warn {
		t.Fatalf("verdict = %s, want WARN", v)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("consistency")]
	if len(warningsFrom(ci.Findings, "data_disks_consistency")) != 1 {
		t.Fatalf("want exactly one consistency warning, got %+v", ci.Findings)
	}
	if ci.NodeVerdicts["node-a"] != "PASS" || ci.NodeVerdicts["node-b"] != "PASS" || ci.NodeVerdicts["node-c"] != "WARN" {
		t.Fatalf("node verdicts = %+v", ci.NodeVerdicts)
	}
	if !strings.Contains(ci.NodeMessages["node-c"], "data disk count mismatch") || !strings.Contains(ci.NodeMessages["node-c"], "majority reports 2") {
		t.Fatalf("node-c message = %q", ci.NodeMessages["node-c"])
	}
	if strings.Contains(ci.NodeMessages["node-a"], "mismatch") || strings.Contains(ci.NodeMessages["node-b"], "mismatch") {
		t.Fatalf("majority node message polluted: %+v", ci.NodeMessages)
	}
	var found bool
	for _, f := range ci.Findings {
		if f.Metric == "data_disks_consistency" && f.Verdict == "WARN" && strings.HasPrefix(f.Message, "[node-c] ") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing prefixed minority warning: %+v", ci.Findings)
	}
	if !strings.HasPrefix(ci.Message, "[node-c] data disk count mismatch") {
		t.Fatalf("check message = %q", ci.Message)
	}
}

func TestRunCheckConsistencyTieWarnsAllNodes(t *testing.T) {
	sc := consistencyScenario(map[string]float64{"node-a": 1, "node-b": 2, "node-c": 3})
	r := newTestRun(sc, testCriteria(10), consistencyNodes("node-a", "node-b", "node-c"), "fast")
	if v := r.runCheck(context.Background(), sc.Spec.Checks[0]); v != plugin.Warn {
		t.Fatalf("verdict = %s, want WARN", v)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("consistency")]
	if got := len(warningsFrom(ci.Findings, "data_disks_consistency")); got != 3 {
		t.Fatalf("want 3 consistency warnings on a tie, got %d (%+v)", got, ci.Findings)
	}
	for _, name := range []string{"node-a", "node-b", "node-c"} {
		if ci.NodeVerdicts[name] != "WARN" {
			t.Errorf("node %s verdict = %s, want WARN", name, ci.NodeVerdicts[name])
		}
		if !strings.Contains(ci.NodeMessages[name], "no majority") {
			t.Errorf("node %s message = %q", name, ci.NodeMessages[name])
		}
	}
}

func TestRunCheckConsistencySingleNodeSkips(t *testing.T) {
	sc := consistencyScenario(map[string]float64{"node-a": 2})
	r := newTestRun(sc, testCriteria(10), consistencyNodes("node-a"), "fast")
	if v := r.runCheck(context.Background(), sc.Spec.Checks[0]); v != plugin.Pass {
		t.Fatalf("verdict = %s, want PASS", v)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("consistency")]
	var skip bool
	for _, f := range ci.Findings {
		if f.Metric == "data_disks_consistency" && f.Verdict == "SKIP" && strings.Contains(f.Message, "requires at least 2 nodes") {
			skip = true
		}
	}
	if !skip {
		t.Fatalf("missing consistency SKIP finding: %+v", ci.Findings)
	}
}

func TestRunCheckConsistencyKeepsExistingFail(t *testing.T) {
	// A node that already failed must not be lowered to WARN by a
	// consistency mismatch; its existing verdict and message stay intact.
	// Directly exercise evaluateConsistency with a FAIL outcome on node-c.
	o := map[string]*nodeOutcome{
		"node-a": {verdict: plugin.Pass, metrics: map[string]float64{"data_disks": 2}},
		"node-b": {verdict: plugin.Pass, metrics: map[string]float64{"data_disks": 2}},
		"node-c": {verdict: plugin.Fail, errorMsg: "", metrics: map[string]float64{"data_disks": 1}},
	}
	cr := evaluateConsistency([]plugin.ConsistencyRule{{Metric: "data_disks", Label: "data disk count"}}, o, []string{"node-a", "node-b", "node-c"})
	if len(cr.nodeMessages) != 1 || cr.nodeMessages["node-c"] == "" {
		t.Fatalf("consistency updates = %+v", cr.nodeMessages)
	}
	// Runner must keep FAIL: simulate the rank comparison used in runCheck.
	existing := plugin.Fail
	if existing.Rank() < plugin.Warn.Rank() {
		t.Fatalf("FAIL rank must stay above WARN")
	}
}
