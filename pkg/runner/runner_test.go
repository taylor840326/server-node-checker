package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/report"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/state"
)

// probePlugin is a deterministic plugin used only by runner tests.
type probePlugin struct{ plugin.Base }

var probeDescriptor = plugin.Descriptor{
	Name: "runnerprobe", Category: "test", Version: "1.0.0",
	Description: "runner test plugin", Checks: []string{"probe"}, Order: 5,
}

func (p *probePlugin) Descriptor() plugin.Descriptor { return probeDescriptor }

func (p *probePlugin) Collect(ctx context.Context, env *plugin.Env) (plugin.Data, error) {
	if b, _ := env.Options["sleep"].(bool); b {
		select {
		case <-ctx.Done():
			return plugin.Data{}, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	if b, _ := env.Options["error"].(bool); b {
		return plugin.Data{}, errors.New("collect boom")
	}
	v := 1.0
	switch x := env.Options["value"].(type) {
	case float64:
		v = x
	case int64:
		v = float64(x)
	case int:
		v = float64(x)
	}
	if env.Node.Name == "node-b" {
		v += 10
	}
	return plugin.Data{Metrics: map[string]float64{"value": v}, Evidence: "probe evidence"}, nil
}

func init() {
	plugin.Register(func() plugin.Plugin { return &probePlugin{Base: plugin.Base{Desc: probeDescriptor}} })
}

func f(v float64) *float64 { return &v }

func testScenario(opts map[string]any) *scenario.Scenario {
	return &scenario.Scenario{
		APIVersion: "snc/v1", Kind: "Scenario",
		Metadata: scenario.Metadata{Name: "t", Version: "1.0.0"},
		Spec: scenario.Spec{
			DefaultProfile: "fast",
			Profiles:       map[string]scenario.ProfileDef{"fast": {DefaultDuration: "1h"}},
			Checks: []scenario.CheckSpec{{
				Name: "probe", Plugin: "runnerprobe", Options: opts,
			}},
		},
	}
}

func testCriteria(threshold float64) criteria.Criteria {
	return criteria.Criteria{
		APIVersion: "snc/v1", Kind: "Criteria",
		Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{
			"probe": {
				Missing: criteria.MissingError,
				Rules: []criteria.Rule{{
					Metric: "value", Op: ">=", Value: f(threshold),
					Severity: criteria.SeverityFail, Source: "test",
				}},
			},
		}},
	}
}

func newTestRun(sc *scenario.Scenario, crit criteria.Criteria, nodes []node.Node, profile string) *run {
	st := state.NewStore(sc.Metadata.Name, sc.Metadata.Version, "", profile)
	started := time.Now()
	r := &run{
		opts: Options{
			Scenario: sc, Profile: profile, Nodes: nodes, Criteria: crit,
			RunID: "test-run", Store: st, StartedAt: started,
		},
		st: st, started: started,
	}
	r.initState()
	for i, n := range nodes {
		r.rts = append(r.rts, &nodeRuntime{
			idx: i, node: n, exec: node.NewLocal(n.Name), online: true, platform: "linux/amd64",
		})
	}
	return r
}

func TestRunCheckPass(t *testing.T) {
	sc := testScenario(map[string]any{"value": int64(20)})
	nodes := []node.Node{{Name: "local", Address: "127.0.0.1", Role: node.RoleControl}}
	r := newTestRun(sc, testCriteria(10), nodes, "fast")
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Pass {
		t.Fatalf("verdict = %s, want PASS", v)
	}
	r.finish(context.Background(), false)
	snap := r.st.Snapshot()
	if snap.Summary.Verdict != "PASS" || report.ExitCode(snap) != 0 {
		t.Fatalf("snapshot verdict=%s exit=%d", snap.Summary.Verdict, report.ExitCode(snap))
	}
	ci := snap.Checks[r.findCheck("probe")]
	if ci.Verdict != "PASS" || ci.State != state.CheckDone {
		t.Errorf("check = %+v", ci)
	}
	if len(ci.Metrics) != 1 || ci.Metrics[0].Key != "value" || ci.Metrics[0].Display != "20.00" {
		t.Errorf("metrics = %+v", ci.Metrics)
	}
	if ci.NodeVerdicts["local"] != "PASS" {
		t.Errorf("node verdicts = %v", ci.NodeVerdicts)
	}
}

func TestRunCheckFail(t *testing.T) {
	sc := testScenario(map[string]any{"value": int64(5)})
	nodes := []node.Node{{Name: "local", Address: "127.0.0.1", Role: node.RoleControl}}
	r := newTestRun(sc, testCriteria(10), nodes, "fast")
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Fail {
		t.Fatalf("verdict = %s, want FAIL", v)
	}
	r.finish(context.Background(), false)
	snap := r.st.Snapshot()
	if report.ExitCode(snap) != 1 {
		t.Fatalf("exit = %d, want 1", report.ExitCode(snap))
	}
	ci := snap.Checks[r.findCheck("probe")]
	if len(ci.Findings) != 1 || ci.Findings[0].Metric != "value" || ci.Findings[0].Actual != 5 {
		t.Errorf("findings = %+v", ci.Findings)
	}
	if snap.Summary.ChecksFailed != 1 {
		t.Errorf("summary = %+v", snap.Summary)
	}
}

func TestRunCheckCollectError(t *testing.T) {
	sc := testScenario(map[string]any{"error": true})
	nodes := []node.Node{{Name: "local", Address: "127.0.0.1", Role: node.RoleControl}}
	r := newTestRun(sc, testCriteria(10), nodes, "fast")
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Error {
		t.Fatalf("verdict = %s, want ERROR", v)
	}
	r.finish(context.Background(), false)
	snap := r.st.Snapshot()
	if report.ExitCode(snap) != 2 {
		t.Fatalf("exit = %d, want 2", report.ExitCode(snap))
	}
	if !strings.Contains(snap.Checks[r.findCheck("probe")].Error, "collect boom") {
		t.Errorf("error text = %q", snap.Checks[r.findCheck("probe")].Error)
	}
}

func TestRunCheckCanceled(t *testing.T) {
	sc := testScenario(map[string]any{"sleep": true})
	nodes := []node.Node{{Name: "local", Address: "127.0.0.1", Role: node.RoleControl}}
	r := newTestRun(sc, testCriteria(10), nodes, "fast")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	v := r.runCheck(ctx, sc.Spec.Checks[0])
	if v != plugin.Error {
		t.Fatalf("verdict = %s, want ERROR", v)
	}
	r.finish(ctx, true)
	snap := r.st.Snapshot()
	if snap.Status.State != state.RunInterrupted || report.ExitCode(snap) != 2 {
		t.Fatalf("state=%s exit=%d", snap.Status.State, report.ExitCode(snap))
	}
}

func TestRunCheckMultiNodeAggregation(t *testing.T) {
	sc := testScenario(map[string]any{"value": int64(20)})
	nodes := []node.Node{
		{Name: "node-a", Address: "127.0.0.1", Role: node.RoleControl},
		{Name: "node-b", Address: "127.0.0.1", Role: node.RoleWorker},
	}
	r := newTestRun(sc, testCriteria(10), nodes, "fast")
	// node-b is a worker in real runs; force its executor to local for the test.
	r.rts[1].node.Role = node.RoleControl
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Pass {
		t.Fatalf("verdict = %s, want PASS", v)
	}
	ci := r.st.Snapshot().Checks[r.findCheck("probe")]
	// mean of 20 and 30
	if got := ci.Metrics[0].Value; got != 25 {
		t.Errorf("mean metric = %v, want 25", got)
	}
	if len(ci.NodeVerdicts) != 2 {
		t.Errorf("node verdicts = %v", ci.NodeVerdicts)
	}
	if !strings.Contains(ci.Evidence, "[node-a]") || !strings.Contains(ci.Evidence, "[node-b]") {
		t.Errorf("evidence = %q", ci.Evidence)
	}
}

func TestHelpers(t *testing.T) {
	if got := checkDisplayName("connectivity"); got != "Node Connectivity" {
		t.Errorf("display name = %q", got)
	}
	agg := aggregateMetrics(map[string][]float64{
		"value":            {10, 20},
		"compute_errors":   {1, 2},
		"oom_events":       {1, 0},
		"exit_code":        {0, 7},
		"workers":          {4, 4},
		"cpu_busy_percent": {95.5},
	})
	byKey := map[string]state.MetricInfo{}
	for _, m := range agg {
		byKey[m.Key] = m
	}
	if byKey["value"].Value != 15 {
		t.Errorf("mean = %v", byKey["value"].Value)
	}
	if byKey["compute_errors"].Value != 3 || byKey["oom_events"].Value != 1 {
		t.Errorf("sum = %v/%v", byKey["compute_errors"].Value, byKey["oom_events"].Value)
	}
	if byKey["exit_code"].Value != 7 {
		t.Errorf("exit_code = %v", byKey["exit_code"].Value)
	}
	if byKey["workers"].Value != 8 {
		t.Errorf("workers = %v", byKey["workers"].Value)
	}
	if byKey["cpu_busy_percent"].Display != "95.5%" {
		t.Errorf("percent display = %q", byKey["cpu_busy_percent"].Display)
	}
	if got := prettyMetric("compute_errors"); got != "Compute errors" {
		t.Errorf("prettyMetric = %q", got)
	}
	if got := formatMetric("duration_sec", 1.26); got != "1.3s" {
		t.Errorf("formatMetric(duration_sec) = %q", got)
	}
	if got := formatMetric("exit_code", 2); got != "2" {
		t.Errorf("formatMetric(exit_code) = %q", got)
	}
	if got := sanitize("../a b"); got != ".._a_b" {
		t.Errorf("sanitize = %q", got)
	}
	if got := sanitize(""); got != "dev" {
		t.Errorf("sanitize empty = %q", got)
	}
	if got := shortSHA("0123456789abcdef"); got != "0123456789ab" {
		t.Errorf("shortSHA = %q", got)
	}
	if got := shellQuote("a'b"); got != `'a'\''b'` {
		t.Errorf("shellQuote = %q", got)
	}
	if got := binaryRemotePath("run/1"); !strings.HasSuffix(got, "-run_1/snc") || !strings.HasPrefix(got, "/tmp/snc-") {
		t.Errorf("binaryRemotePath = %q", got)
	}
	if got := nodeMessage(plugin.Pass, nil); got != "all rules passed" {
		t.Errorf("nodeMessage = %q", got)
	}
	if got := checkMessage(plugin.Error, nil, "boom"); got != "boom" {
		t.Errorf("checkMessage = %q", got)
	}
	if got := checkLogLevel(plugin.Fail); got != "FAIL" {
		t.Errorf("checkLogLevel = %q", got)
	}
}
