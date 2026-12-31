package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo/repotest"
)

const scenarioYAML = `apiVersion: snc/v1
kind: Scenario
metadata:
  name: testscn
  version: 1.0.0
  description: test scenario
spec:
  defaultProfile: fast
  profiles:
    fast:
      defaultDuration: 1h
    durable:
      defaultDuration: 24h
  checks:
    - name: cpu
      plugin: cpu
      profiles:
        fast:
          duration: 10m
      options:
        method: all
`

func testProvider(t *testing.T) plugin.Provider {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	repoDir := repotest.WriteLocalRepo(t)
	m, err := pluginrepo.NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := m.AddRepo(context.Background(), repoDir, "local", "main", false); err != nil {
		t.Fatalf("AddRepo: %v", err)
	}
	return m
}

func writeTempScenario(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "testscn.yaml")
	if err := os.WriteFile(path, []byte(scenarioYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadScenario(t *testing.T) {
	path := writeTempScenario(t)
	sc, err := LoadScenario(path, "")
	if err != nil {
		t.Fatalf("LoadScenario: %v", err)
	}
	if sc.Metadata.Name != "testscn" {
		t.Errorf("name = %q", sc.Metadata.Name)
	}
	if _, err := LoadScenario("no-such-scenario", t.TempDir()); err == nil {
		t.Error("expected error for missing scenario")
	} else if CodeOf(err) != 2 {
		t.Errorf("missing scenario code = %d, want 2", CodeOf(err))
	}
}

func TestParseCheckParams(t *testing.T) {
	path := writeTempScenario(t)
	sc, err := LoadScenario(path, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := ParseCheckParams([]string{"cpu.workers=8", "cpu.method=vm", "cpu.ratio=0.5", `cpu.labels={"rack":"a1","zone":2}`, `cpu.list=[1,"x",true]`}, sc)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if out["cpu"]["workers"] != int64(8) || out["cpu"]["method"] != "vm" || out["cpu"]["ratio"] != 0.5 {
		t.Errorf("parsed = %#v", out)
	}
	labels, ok := out["cpu"]["labels"].(map[string]any)
	if !ok || labels["rack"] != "a1" || labels["zone"] != float64(2) {
		t.Errorf("labels = %#v", out["cpu"]["labels"])
	}
	list, ok := out["cpu"]["list"].([]any)
	if !ok || len(list) != 3 || list[0] != float64(1) || list[1] != "x" || list[2] != true {
		t.Errorf("list = %#v", out["cpu"]["list"])
	}
	bad := []string{"cpu.duration=5m", "cpu.noequals", "unknown.cpu=1", "cpu.workers="}
	bad = append(bad, `cpu.labels={"rack":}`, `cpu.list=[1,`)
	for _, p := range bad {
		if _, err := ParseCheckParams([]string{p}, sc); err == nil {
			t.Errorf("ParseCheckParams(%q) should fail", p)
		}
	}
}

func TestFilterChecks(t *testing.T) {
	path := writeTempScenario(t)
	sc, err := LoadScenario(path, "")
	if err != nil {
		t.Fatal(err)
	}
	only, err := FilterChecks(sc, nil, []string{"cpu"})
	if err != nil {
		t.Fatal(err)
	}
	if len(only.EnabledChecks()) != 1 || only.EnabledChecks()[0].Name != "cpu" {
		t.Errorf("only = %+v", only.EnabledChecks())
	}
	skip, err := FilterChecks(sc, []string{"cpu"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(skip.EnabledChecks()) != 0 {
		t.Errorf("skip left %d enabled checks", len(skip.EnabledChecks()))
	}
	if _, err := FilterChecks(sc, []string{"nope"}, nil); err == nil {
		t.Error("unknown check should fail")
	}
}

func TestBuildPlan(t *testing.T) {
	path := writeTempScenario(t)
	sc, err := LoadScenario(path, "")
	if err != nil {
		t.Fatal(err)
	}
	nodes, _, err := LoadNodes("", node.FlagOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	prov := testProvider(t)
	crit, src, err := LoadCriteria(prov, sc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := crit.Spec.Checks["cpu"]; !ok {
		t.Errorf("criteria missing cpu check: %v", crit.Spec.Checks)
	}
	if len(src) == 0 {
		t.Error("criteria sources empty")
	}
	plan, err := BuildPlan(prov, sc, "fast", 0, nil, nodes, src)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(plan.Checks) != 2 {
		t.Fatalf("checks = %d, want connectivity + cpu", len(plan.Checks))
	}
	if plan.Checks[0].Name != "connectivity" {
		t.Errorf("first check = %q, want connectivity", plan.Checks[0].Name)
	}
	cpu := plan.Checks[1]
	if cpu.Name != "cpu" || cpu.Duration != 10*time.Minute {
		t.Errorf("cpu check = %+v", cpu)
	}
	if !strings.Contains(cpu.Method, "stress-ng") {
		t.Errorf("cpu method = %q", cpu.Method)
	}
	if len(plan.Dependencies) != 1 || plan.Dependencies[0].Name != "stress-ng" {
		t.Errorf("deps = %+v", plan.Dependencies)
	}

	// --duration overrides every check.
	plan2, err := BuildPlan(prov, sc, "fast", 2*time.Minute, map[string]map[string]any{"cpu": {"workers": 4}}, nodes, src)
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Checks[1].Duration != 2*time.Minute {
		t.Errorf("override duration = %v", plan2.Checks[1].Duration)
	}
	if plan2.Checks[1].Options["workers"] != 4 {
		t.Errorf("override options = %v", plan2.Checks[1].Options)
	}

	// durable falls back to the profile default when the check does not override it.
	plan3, err := BuildPlan(prov, sc, "durable", 0, nil, nodes, src)
	if err != nil {
		t.Fatal(err)
	}
	if plan3.Checks[1].Duration != 24*time.Hour {
		t.Errorf("durable duration = %v, want 24h", plan3.Checks[1].Duration)
	}

	var buf strings.Builder
	PrintPlan(&buf, plan)
	for _, want := range []string{"testscn", "stress-ng", "dry-run", "connectivity", "cpu"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("plan output missing %q:\n%s", want, buf.String())
		}
	}

	if _, err := BuildPlan(prov, sc, "nope", 0, nil, nodes, src); err == nil {
		t.Error("unknown profile should fail")
	}
}

func TestRunDryRun(t *testing.T) {
	path := writeTempScenario(t)
	var out, errw strings.Builder
	code := Run(context.Background(), &CheckOptions{
		ScenarioArg: path, Profile: "fast", DryRun: true,
		Plugins: testProvider(t),
		Out:     &out, Err: &errw,
	})
	if code != 0 {
		t.Fatalf("dry-run exit = %d, stderr=%s", code, errw.String())
	}
	if !strings.Contains(out.String(), "dry-run") {
		t.Errorf("dry-run output = %s", out.String())
	}
}

func TestRunNeedsYes(t *testing.T) {
	path := writeTempScenario(t)
	var out, errw strings.Builder
	code := Run(context.Background(), &CheckOptions{
		ScenarioArg: path, Profile: "fast", Yes: false,
		Plugins: testProvider(t),
		Out:     &out, Err: &errw,
	})
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2", code)
	}
	if !strings.Contains(errw.String(), "--yes") {
		t.Errorf("stderr = %s, want hint about --yes", errw.String())
	}
}

func TestPluginsDownloadRequiresYes(t *testing.T) {
	cfg := t.TempDir()
	data := t.TempDir()
	state := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_STATE_HOME", state)
	repoDir := repotest.WriteLocalRepo(t)

	var out, errb strings.Builder
	o := &PluginRepoOptions{Repo: repoDir, Name: "local", Branch: "main", Out: &out, Err: &errb}
	if code := PluginsAdd(context.Background(), o); code != 2 {
		t.Fatalf("add without --yes exit = %d, want 2 (out=%s err=%s)", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), "requires --yes") {
		t.Errorf("stderr = %q", errb.String())
	}
	if !strings.Contains(out.String(), "repo local") {
		t.Errorf("missing plan in stdout: %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(cfg, "snc", "plugins", "repos.yaml")); err == nil {
		t.Error("registry written despite missing --yes")
	}
	if _, err := os.Stat(filepath.Join(data, "snc", "plugins", "local")); err == nil {
		t.Error("plugin data written despite missing --yes")
	}

	out.Reset()
	errb.Reset()
	o = &PluginRepoOptions{Repo: repoDir, Name: "local", Branch: "main", Yes: true, Out: &out, Err: &errb}
	if code := PluginsAdd(context.Background(), o); code != 0 {
		t.Fatalf("add with --yes exit = %d (err=%s)", code, errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := PluginsUpdate(context.Background(), &PluginRepoOptions{Names: []string{"local"}, Out: &out, Err: &errb}); code != 2 {
		t.Fatalf("update without --yes exit = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "requires --yes") {
		t.Errorf("update stderr = %q", errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := PluginsUpdate(context.Background(), &PluginRepoOptions{Names: []string{"local"}, Yes: true, Out: &out, Err: &errb}); code != 0 {
		t.Fatalf("update with --yes exit = %d (err=%s)", code, errb.String())
	}
}

func TestApplyEnabledCheckParams(t *testing.T) {
	path := writeTempScenario(t)
	sc, err := LoadScenario(path, "")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a scenario check that is disabled by default (e.g. iperf2).
	disabled := false
	sc.Spec.Checks[0].Enabled = &disabled
	if len(sc.EnabledChecks()) != 0 {
		t.Fatalf("expected no enabled checks, got %d", len(sc.EnabledChecks()))
	}
	params, err := ParseCheckParams([]string{"cpu.enabled=true"}, sc)
	if err != nil {
		t.Fatalf("ParseCheckParams: %v", err)
	}
	out, err := ApplyEnabledCheckParams(sc, params)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.EnabledChecks()) != 1 || out.EnabledChecks()[0].Name != "cpu" {
		t.Errorf("enabled checks = %+v", out.EnabledChecks())
	}
	// The original scenario still has cpu disabled (copy-on-write).
	if sc.Spec.Checks[0].Enabled == nil || *sc.Spec.Checks[0].Enabled {
		t.Errorf("original scenario check was mutated: %+v", sc.Spec.Checks[0])
	}
	if _, ok := params["cpu"]["enabled"]; ok {
		t.Errorf("enabled param was not consumed: %+v", params)
	}
	if _, err := ApplyEnabledCheckParams(sc, map[string]map[string]any{"cpu": {"enabled": "yes"}}); err == nil {
		t.Error("non-boolean enabled should fail")
	}
}
