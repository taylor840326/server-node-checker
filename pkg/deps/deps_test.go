package deps

import (
	"context"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/node"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.18.02", "0.18.02", 0},
		{"0.18.02", "0.18.0", 1},
		{"0.17.0", "0.18.02", -1},
		{"1.2.3", "1.2.3-rc1", 0},
		{"2.0", "10.0", -1},
		{"1", "1.0.0", 0},
	}
	for _, c := range cases {
		got := VersionCompare(c.a, c.b)
		switch {
		case c.want < 0 && got >= 0, c.want > 0 && got <= 0, c.want == 0 && got != 0:
			t.Errorf("VersionCompare(%q, %q) = %d, want sign %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSplitVersion(t *testing.T) {
	if got := splitVersion("v0.18.02"); !reflect.DeepEqual(got, []int{0, 18, 2}) {
		t.Errorf("splitVersion = %v", got)
	}
	if got := splitVersion("1.2.3-beta"); len(got) != 3 || got[2] != 3 {
		t.Errorf("splitVersion prerelease = %v", got)
	}
}

func TestPlatformSupported(t *testing.T) {
	req := plugin.Requirement{Name: "stress-ng", MinVersion: "0.18.0", Platforms: []string{"linux/amd64", "linux/arm64"}}
	if !PlatformSupported(req, "linux/amd64") || !PlatformSupported(req, "linux/arm64") {
		t.Error("declared platforms should be supported")
	}
	if PlatformSupported(req, "darwin/arm64") {
		t.Error("undeclared platform should not be supported")
	}
	// Empty Platforms means "no restriction".
	req.Platforms = nil
	if !PlatformSupported(req, "windows/amd64") || !PlatformSupported(req, "linux/amd64") {
		t.Error("empty platforms should support every platform")
	}
}

func TestCollect(t *testing.T) {
	descs := []plugin.Descriptor{
		{Name: "cpu", Requirements: []plugin.Requirement{
			{Name: "stress-ng", MinVersion: "0.18.0", Apt: "stress-ng", Dnf: "stress-ng"},
			{Name: "hwloc", MinVersion: "2.0.0", Apt: "hwloc", Dnf: "hwloc"},
		}},
		{Name: "memory", Requirements: []plugin.Requirement{
			{Name: "stress-ng", MinVersion: "0.19.0", Apt: "stress-ng", Dnf: "stress-ng"},
			{Name: "stress-ng", MinVersion: "0.18.5", Apt: "stress-ng"},
		}},
	}
	got := Collect(descs)
	if len(got) != 2 {
		t.Fatalf("Collect returned %d requirements: %+v", len(got), got)
	}
	// Requirement with highest MinVersion wins for a duplicate name.
	var stress plugin.Requirement
	for _, r := range got {
		if r.Name == "stress-ng" {
			stress = r
		}
	}
	if stress.MinVersion != "0.19.0" {
		t.Errorf("stress-ng minVersion = %q, want 0.19.0", stress.MinVersion)
	}
}

func TestParseManifestAndToolAsset(t *testing.T) {
	raw := `{
  "schemaVersion": "1",
  "tools": {
    "stress-ng": {
      "minVersion": "0.18.0",
      "repo": "taylor840326/server-node-checker-plugins",
      "releaseTag": "tools-stress-ng-0.18.07",
      "assets": {"linux/amd64": "stress-ng-linux-amd64"},
      "sha256": {"linux/amd64": "29c72424430cb57877cfdc5ee46aaca65d42621b967be50c72e764b58b95c5ac"},
      "apt": "stress-ng",
      "dnf": "stress-ng"
    }
  }
}`
	m, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	spec := m.Tools["stress-ng"]
	tool := Tool{Name: "stress-ng", Requirement: plugin.Requirement{Name: "stress-ng", MinVersion: "0.18.0"}, Spec: spec}
	if got := tool.AssetURL("linux/amd64"); got != "https://github.com/taylor840326/server-node-checker-plugins/releases/download/tools-stress-ng-0.18.07/stress-ng-linux-amd64" {
		t.Errorf("AssetURL = %q", got)
	}
	if tool.AssetURL("linux/arm64") != "" {
		t.Error("unpinned platform should have no asset URL")
	}
	if got := tool.SHA256("linux/amd64"); got != spec.Sha256["linux/amd64"] {
		t.Errorf("SHA256 = %q", got)
	}
	if _, err := ParseManifest([]byte(strings.Replace(raw, `"schemaVersion": "1"`, `"schemaVersion": "2"`, 1))); err == nil {
		t.Error("want schemaVersion error")
	}
	if _, err := ParseManifest([]byte(strings.Replace(raw, "29c72424430cb57877cfdc5ee46aaca65d42621b967be50c72e764b58b95c5ac", "bad", 1))); err == nil {
		t.Error("want sha256 validation error")
	}
	badPaths := `{"schemaVersion":"1","tools":{"ib_send_bw":{"minVersion":"5.0","paths":["relative/ib_send_bw"]}}}`
	if _, err := ParseManifest([]byte(badPaths)); err == nil {
		t.Error("want absolute path validation error")
	}
	pat := `{"schemaVersion":"1","tools":{"ib_send_bw":{"minVersion":"5.0","paths":["/usr/bin/ib_send_bw"],"versionArgs":["--version"],"versionPattern":"(?i)version\\s+([0-9.]+)"}}}`
	if _, err := ParseManifest([]byte(pat)); err != nil {
		t.Errorf("valid custom probe manifest rejected: %v", err)
	}
}

func TestCollectToolsResolvesAndDetectsConflict(t *testing.T) {
	descs := []plugin.Descriptor{
		{Name: "cpu", Requirements: []plugin.Requirement{{Name: "stress-ng", MinVersion: "0.18.0"}}},
		{Name: "memory", Requirements: []plugin.Requirement{{Name: "stress-ng", MinVersion: "0.19.0"}}},
	}
	man, err := ParseManifest([]byte(`{"schemaVersion":"1","tools":{"stress-ng":{"minVersion":"0.18.0","apt":"stress-ng"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	res := fakeResolver{
		"cpu":    depsToolSource{repo: "official", spec: man.Tools["stress-ng"]},
		"memory": depsToolSource{repo: "official", spec: man.Tools["stress-ng"]},
	}
	tools, err := CollectTools(descs, res)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Requirement.MinVersion != "0.19.0" || tools[0].PluginRepo != "official" || tools[0].Requirement.Apt != "stress-ng" {
		t.Errorf("tools = %+v", tools)
	}
	other := man.Tools["stress-ng"]
	other.Apt = "other-apt"
	res["memory"] = depsToolSource{repo: "private", spec: other}
	if _, err := CollectTools(descs, res); err == nil || !strings.Contains(err.Error(), "conflicting definitions") {
		t.Errorf("conflict err = %v", err)
	}
}

type depsToolSource struct {
	repo string
	spec ToolSpec
}

type fakeResolver map[string]depsToolSource

func (r fakeResolver) LookupTool(pluginName, toolName string) (ToolSource, bool) {
	if toolName != "stress-ng" {
		return ToolSource{}, false
	}
	src, ok := r[pluginName]
	if !ok {
		return ToolSource{}, false
	}
	return ToolSource{Repo: src.repo, Spec: src.spec}, true
}

func TestEffectivePlatformTitle(t *testing.T) {
	if got := EffectivePlatformTitle("n1", "linux/amd64"); got != "n1 (linux/amd64)" {
		t.Errorf("effective platform title = %q", got)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"plain":      "'plain'",
		"with space": "'with space'",
		"it's":       `'it'\''s'`,
		"":           "''",
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProxyEnv(t *testing.T) {
	got := proxyEnv(map[string]string{"HTTP_PROXY": "http://p:1"})
	if got["HTTP_PROXY"] != "http://p:1" {
		t.Errorf("proxyEnv = %v", got)
	}
}

type probeExec struct {
	outputs map[string]string
	calls   [][]string
}

func (e *probeExec) Name() string { return "fake" }
func (e *probeExec) Run(ctx context.Context, argv []string, opts node.RunOptions) (node.Result, error) {
	e.calls = append(e.calls, append([]string{}, argv...))
	key := strings.Join(argv, " ")
	if out, ok := e.outputs[key]; ok {
		return node.Result{ExitCode: 0, Stdout: out}, nil
	}
	return node.Result{ExitCode: 127, Stderr: "not found"}, nil
}
func (e *probeExec) Start(ctx context.Context, argv []string, opts node.RunOptions, onLine func(string)) (node.Handle, error) {
	return nil, nil
}
func (e *probeExec) Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error {
	return nil
}
func (e *probeExec) Close() error { return nil }

func TestProbePathsVersionArgsAndPattern(t *testing.T) {
	exec := &probeExec{outputs: map[string]string{
		"/usr/bin/ib_send_bw --version": "ib_send_bw version: 27.0.1",
		"/opt/tool --ver":               "Tool build 2.4",
		"/opt/unk --ver":                "Tool build OK",
	}}
	tool := Tool{
		Name: "ib_send_bw",
		Requirement: plugin.Requirement{
			Name:       "ib_send_bw",
			MinVersion: "5.0",
		},
		Spec: ToolSpec{
			Paths:          []string{"/missing/ib_send_bw", "/usr/bin/ib_send_bw"},
			VersionArgs:    []string{"--version"},
			VersionPattern: `(?i)version:\s*([0-9.]+)`,
		},
	}
	res := Probe(context.Background(), exec, tool, "linux/amd64")
	if res.Status != StatusOK || res.Found != "27.0.1" || res.Path != "/usr/bin/ib_send_bw" {
		t.Errorf("probe = %+v", res)
	}
	// A configured path whose version is too old is reported (PATH fallback is
	// not consulted when a configured path exists).
	old := tool
	old.Requirement.MinVersion = "28.0"
	if r := Probe(context.Background(), exec, old, "linux/amd64"); r.Status != StatusOld || r.Path != "/usr/bin/ib_send_bw" {
		t.Errorf("old probe = %+v", r)
	}
	// Custom version args and pattern (no capture group -> whole match).
	custom := Tool{
		Name:        "tool",
		Requirement: plugin.Requirement{Name: "tool", MinVersion: "2.0"},
		Spec:        ToolSpec{Paths: []string{"/opt/tool"}, VersionArgs: []string{"--ver"}, VersionPattern: `[0-9]+\.[0-9]+`},
	}
	if r := Probe(context.Background(), exec, custom, "linux/amd64"); r.Status != StatusOK || r.Found != "2.4" {
		t.Errorf("custom probe = %+v", r)
	}
	// Unparsable version on a running tool is unknown, not ok/missing.
	unk := Tool{Name: "x", Requirement: plugin.Requirement{Name: "x"}, Spec: ToolSpec{Paths: []string{"/opt/unk"}, VersionArgs: []string{"--ver"}}}
	if r := Probe(context.Background(), exec, unk, "linux/amd64"); r.Status != StatusUnknown {
		t.Errorf("unknown probe = %+v", r)
	}
}
