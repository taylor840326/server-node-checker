package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo/repotest"
	"github.com/taylor840326/server-node-checker/pkg/report"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/state"
	"github.com/taylor840326/server-node-checker/pkg/version"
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

type fakeHandle struct{ res node.Result }

func (h *fakeHandle) Wait() node.Result { return h.res }
func (h *fakeHandle) Stop() error       { return nil }

// fakePluginExec simulates a remote/local executor for external plugin
// dispatch tests. It keeps copied files in memory and streams NDJSON events
// when a plugin binary is started.
type fakePluginExec struct {
	files  map[string][]byte
	starts [][]string
	events []string
}

func (f *fakePluginExec) Name() string { return "fake" }
func (f *fakePluginExec) Run(ctx context.Context, argv []string, opts node.RunOptions) (node.Result, error) {
	if len(argv) >= 3 && argv[0] == "sh" && strings.Contains(argv[2], "sha256sum") {
		for _, p := range sortedKeys(f.files) {
			if strings.Contains(argv[2], shellQuote(p)) {
				sum := sha256.Sum256(f.files[p])
				return node.Result{ExitCode: 0, Stdout: hex.EncodeToString(sum[:]) + "  " + p + "\n"}, nil
			}
		}
		return node.Result{ExitCode: 1, Stderr: "no such file"}, nil
	}
	if len(argv) > 0 && strings.HasPrefix(argv[0], "/tmp/snc-") && strings.HasSuffix(argv[0], "/plugins/cpu") && len(argv) > 1 && argv[1] == "collect" {
		return node.Result{ExitCode: 0}, nil
	}
	return node.Result{ExitCode: 0}, nil
}
func (f *fakePluginExec) Start(ctx context.Context, argv []string, opts node.RunOptions, onLine func(string)) (node.Handle, error) {
	f.starts = append(f.starts, argv)
	events := f.events
	if events == nil {
		events = []string{
			`{"type":"metric","metric":"compute_errors","value":0}`,
			`{"type":"metric","metric":"exit_code","value":0}`,
			`{"type":"metric","metric":"cpu_busy_percent","value":99}`,
			`{"type":"result","data":{"metrics":{"compute_errors":0,"exit_code":0,"cpu_busy_percent":99},"evidence":"external plugin evidence"}}`,
		}
	}
	for _, line := range events {
		if onLine != nil {
			onLine(line)
		}
	}
	return &fakeHandle{res: node.Result{ExitCode: 0}}, nil
}
func (f *fakePluginExec) Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	f.files[remotePath] = data
	return nil
}
func (f *fakePluginExec) Close() error { return nil }

func sortedKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestRunnerExternalPluginDispatchAndCollect(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	repoDir := repotest.WriteLocalRepo(t, "cpu")
	m, err := pluginrepo.NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddRepo(context.Background(), repoDir, "local", "main", false); err != nil {
		t.Fatal(err)
	}
	// The local control node and a fake remote worker both need the platform
	// binary; control uses the local file, worker gets a dispatched copy.
	sc := &scenario.Scenario{
		APIVersion: "snc/v1", Kind: "Scenario",
		Metadata: scenario.Metadata{Name: "ext", Version: "1.0.0"},
		Spec: scenario.Spec{
			DefaultProfile: "fast",
			Profiles:       map[string]scenario.ProfileDef{"fast": {DefaultDuration: "1h"}},
			Checks:         []scenario.CheckSpec{{Name: "cpu", Plugin: "cpu"}},
		},
	}
	pl, ok := m.Get("cpu")
	if !ok {
		t.Fatal("cpu plugin not loaded")
	}
	criteria := pl.(interface {
		DefaultCriteria() criteria.Criteria
	}).DefaultCriteria()
	nodes := []node.Node{
		{Name: "ctl", Address: "127.0.0.1", Role: node.RoleControl},
		{Name: "w1", Address: "10.0.0.2", Role: node.RoleWorker, User: "root", Port: 22},
	}
	r := newTestRun(sc, criteria, nodes, "fast")
	r.opts.Plugins = m
	r.opts.Nodes = nodes
	r.opts.RunID = "test-ext"
	r.rts = []*nodeRuntime{
		{idx: 0, node: nodes[0], exec: &fakePluginExec{files: map[string][]byte{}}, online: true, platform: "linux/amd64", pluginBins: map[string]string{}, sudoMode: "root"},
		{idx: 1, node: nodes[1], exec: &fakePluginExec{files: map[string][]byte{}}, online: true, platform: "linux/amd64", pluginBins: map[string]string{}, sudoMode: "root"},
	}
	if err := r.dispatchPlugins(context.Background()); err != nil {
		t.Fatalf("dispatchPlugins: %v", err)
	}
	if r.rts[0].err != nil || r.rts[1].err != nil {
		t.Fatalf("dispatch node errors: %v / %v", r.rts[0].err, r.rts[1].err)
	}
	ctlBin := r.rts[0].pluginBins["cpu"]
	wBin := r.rts[1].pluginBins["cpu"]
	if ctlBin == "" || wBin != "/tmp/snc-"+sanitize(version.Version)+"-test-ext/plugins/cpu" {
		t.Errorf("pluginBins = %q / %q", ctlBin, wBin)
	}
	wexec := r.rts[1].exec.(*fakePluginExec)
	if _, ok := wexec.files[wBin]; !ok {
		t.Errorf("worker plugin binary not copied: %v", wexec.files)
	}

	// Missing platform binary marks the node failed.
	r.rts[1].platform = "linux/riscv64"
	r.rts[1].pluginBins = map[string]string{}
	_ = r.dispatchPlugins(context.Background())
	if r.rts[1].err == nil || !strings.Contains(r.rts[1].err.Error(), "no binary for platform linux/riscv64") {
		t.Errorf("missing platform err = %v", r.rts[1].err)
	}

	// Collect through the external plugin binary protocol on the control node.
	r.rts[1].err = nil
	r.rts[1].platform = "linux/amd64"
	if err := r.dispatchPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := r.runCheck(context.Background(), sc.Spec.Checks[0])
	if v != plugin.Pass {
		t.Fatalf("verdict = %s, want PASS (err=%s)", v, r.st.Snapshot().Checks[r.findCheck("cpu")].Error)
	}
	snap := r.st.Snapshot()
	ci := snap.Checks[r.findCheck("cpu")]
	if len(ci.Metrics) == 0 || ci.Metrics[0].Key == "" {
		t.Errorf("metrics = %+v", ci.Metrics)
	}
	if !strings.Contains(ci.Evidence, "external plugin evidence") {
		t.Errorf("evidence = %q", ci.Evidence)
	}
	for _, rt := range r.rts {
		fe := rt.exec.(*fakePluginExec)
		if len(fe.starts) == 0 || fe.starts[0][1] != "collect" {
			t.Errorf("start calls = %v", fe.starts)
		}
	}
}

func TestPrintFailuresWritesFailureAndErrorReason(t *testing.T) {
	sc := testScenario(map[string]any{"error": true})
	nodes := []node.Node{{Name: "local", Address: "127.0.0.1", Role: node.RoleControl}}
	r := newTestRun(sc, testCriteria(10), nodes, "fast")
	var errBuf bytes.Buffer
	r.opts.Err = &errBuf
	if v := r.runCheck(context.Background(), sc.Spec.Checks[0]); v != plugin.Error {
		t.Fatalf("verdict = %s, want ERROR", v)
	}
	r.printFailures("probe")
	got := errBuf.String()
	if !strings.Contains(got, "[ERROR]") || !strings.Contains(got, "collect boom") {
		t.Fatalf("error output = %q", got)
	}
	// A PASS check produces no output.
	r2 := newTestRun(sc, testCriteria(10), nodes, "fast")
	r2.opts.Err = &errBuf
	errBuf.Reset()
	r2.printFailures("probe")
	if errBuf.Len() != 0 {
		t.Fatalf("pass output = %q", errBuf.String())
	}
}
