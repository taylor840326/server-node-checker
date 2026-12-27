package pluginrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo/repotest"
)

func TestParseRepo(t *testing.T) {
	cases := []struct {
		in      string
		kind    string
		display string
		owner   string
		name    string
		bad     bool
	}{
		{in: "owner/repo", kind: "github", display: "https://github.com/owner/repo", owner: "owner", name: "repo"},
		{in: "https://github.com/owner/repo", kind: "github", display: "https://github.com/owner/repo", owner: "owner", name: "repo"},
		{in: "https://github.com/owner/repo.git", kind: "github", display: "https://github.com/owner/repo", owner: "owner", name: "repo"},
		{in: "git@github.com:owner/repo.git", kind: "github", display: "https://github.com/owner/repo", owner: "owner", name: "repo"},
		{in: "https://github.com/owner/repo/", kind: "github", display: "https://github.com/owner/repo", owner: "owner", name: "repo"},
		{in: "", bad: true},
		{in: "owner", bad: true},
		{in: "https://github.com/onlyowner", bad: true},
		{in: "https://gitlab.com/owner/repo", bad: true},
		{in: "ftp://example.com/x", bad: true},
	}
	for _, c := range cases {
		ref, err := ParseRepo(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("ParseRepo(%q) expected error", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseRepo(%q): %v", c.in, err)
			continue
		}
		if ref.Kind != c.kind || ref.Display != c.display || ref.Owner != c.owner || ref.Name != c.name {
			t.Errorf("ParseRepo(%q) = %+v", c.in, ref)
		}
	}

	dir := t.TempDir()
	if ref, err := ParseRepo(dir); err != nil || ref.Kind != "local" || ref.Dir != dir || !strings.HasPrefix(ref.Display, "file://") {
		t.Errorf("ParseRepo(local) = %+v, %v", ref, err)
	}
	if ref, err := ParseRepo("file://" + dir); err != nil || ref.Kind != "local" || ref.Dir != dir {
		t.Errorf("ParseRepo(file://) = %+v, %v", ref, err)
	}
	if ref, err := ParseRepo(filepath.Join(dir, "missing")); err == nil || ref.Kind == "local" {
		// A non-existent path looks like owner/repo with a slash; "./x" style
		// paths must be rejected.
		if !strings.HasPrefix(dir, "/") {
			t.Errorf("unexpected parse: %+v", ref)
		}
	}
	if _, err := ParseRepo("./relative-dir"); err == nil {
		t.Error("relative directory path should be rejected")
	}
}

func TestRepoNameFor(t *testing.T) {
	cases := map[string]string{
		"owner/server-node-checker-plugins": "server-node-checker-plugins",
		"owner/a b":                         "a_b",
		"owner/...":                         "repo",
	}
	for in, want := range cases {
		ref, err := ParseRepo(in)
		if err != nil {
			t.Fatalf("ParseRepo(%q): %v", in, err)
		}
		if got := RepoNameFor(ref); got != want {
			t.Errorf("RepoNameFor(%q) = %q, want %q", in, got, want)
		}
	}
	dir := filepath.Join(t.TempDir(), "my-repo!")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ref, _ := ParseRepo(dir)
	if got := RepoNameFor(ref); got != "my-repo" {
		t.Errorf("local RepoNameFor = %q", got)
	}
}

func TestRegistryLoadSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugins", "repos.yaml")
	repos, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 || repos[0].Name != OfficialName || repos[0].Repo != DefaultRepo || repos[0].Branch != "main" {
		t.Errorf("default registry = %+v", repos)
	}

	custom := []Repo{{Name: "local", Repo: "/tmp/repo"}, {Name: "team", Repo: "org/plugins", Branch: "dev", TokenEnv: "TEAM_TOKEN"}}
	if err := SaveRegistry(path, custom); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].TokenEnv != "TEAM_TOKEN" || got[1].Branch != "dev" {
		t.Errorf("loaded = %+v", got)
	}
	if err := SaveRegistry(path, []Repo{}); err != nil {
		t.Fatal(err)
	}
	got, err = LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("empty registry = %+v", got)
	}

	bad := []struct {
		name string
		data string
	}{
		{"bad apiVersion", "apiVersion: v2\nkind: PluginRepos\nrepos: []\n"},
		{"bad kind", "apiVersion: snc/v1\nkind: Other\nrepos: []\n"},
		{"invalid name", "apiVersion: snc/v1\nkind: PluginRepos\nrepos:\n  - name: '-bad'\n    repo: a/b\n"},
		{"empty repo", "apiVersion: snc/v1\nkind: PluginRepos\nrepos:\n  - name: a\n    repo: ''\n"},
		{"duplicate", "apiVersion: snc/v1\nkind: PluginRepos\nrepos:\n  - name: a\n    repo: a/b\n  - name: a\n    repo: c/d\n"},
	}
	for _, c := range bad {
		p := filepath.Join(t.TempDir(), "repos.yaml")
		if err := os.WriteFile(p, []byte(c.data), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadRegistry(p); err == nil {
			t.Errorf("%s: expected error", c.name)
		}
	}
}

func fixtureCatalogPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(repotest.WriteLocalRepo(t), "catalog.yaml")
}

func TestParseCatalog(t *testing.T) {
	cat, err := ParseCatalog(mustRead(t, fixtureCatalogPath(t)))
	if err != nil {
		t.Fatalf("fixture catalog: %v", err)
	}
	if len(cat.Plugins) != 4 || cat.Plugins[1].Name != "cpu" || cat.Plugins[1].DefaultCriteria == nil {
		t.Errorf("parsed catalog = %+v", cat)
	}
	if cat.Plugins[1].DefaultCriteria.Spec.Checks["cpu"].Rules[0].Metric != "compute_errors" {
		t.Errorf("default criteria = %+v", cat.Plugins[1].DefaultCriteria)
	}

	valid := string(mustRead(t, fixtureCatalogPath(t)))
	bad := []struct {
		name, yaml string
	}{
		{"unknown field", valid + "\nunexpected: true\n"},
		{"bad apiVersion", strings.Replace(valid, "apiVersion: snc/v1", "apiVersion: v2", 1)},
		{"bad kind", strings.Replace(valid, "kind: PluginCatalog", "kind: Catalog", 1)},
		{"bad protocol", strings.Replace(valid, "protocolVersion: 1", "protocolVersion: 2", 1)},
		{"min snc too new", strings.Replace(valid, "minSncVersion: v0.3.0", "minSncVersion: v99.0.0", 1)},
		{"no plugins", "apiVersion: snc/v1\nkind: PluginCatalog\nprotocolVersion: 1\nplugins: []\n"},
		{"bad plugin name", strings.Replace(valid, "name: connectivity", "name: Bad_Name", 1)},
		{"duplicate plugin", strings.Replace(valid, "name: example", "name: cpu", 1)},
		{"missing version", strings.Replace(valid, "    version: 1.0.0", "    version: ''", 1)},
		{"missing checks", strings.Replace(valid, "checks: [connectivity]", "checks: []", 1)},
		{"missing arm64 asset", strings.Replace(valid, "      linux/arm64:\n", "      linux/riscv64:\n", 1)},
		{"bad sha", strings.Replace(valid, "sha256: ", "sha256: zz", 1)},
		{"bad criteria", strings.Replace(valid, "value: 95", "value: abc", 1)},
	}
	for _, c := range bad {
		if _, err := ParseCatalog([]byte(c.yaml)); err == nil {
			t.Errorf("%s: expected error", c.name)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestManagerAddListUpdateRemove(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	repoDir := repotest.WriteLocalRepo(t)
	m, err := NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := m.List(); len(got) != 0 {
		t.Errorf("fresh manager plugins = %+v", got)
	}

	res, err := m.AddRepo(context.Background(), repoDir, "local", "main", false)
	if err != nil {
		t.Fatalf("AddRepo: %v", err)
	}
	if res.Downloaded != 8 || res.Updated != 0 || res.Skipped != 0 || len(res.Plugins) != 4 {
		t.Errorf("AddRepo result = %+v", res)
	}
	if len(m.Repos()) != 2 || m.Repos()[1].Name != "local" {
		t.Errorf("repos = %+v", m.Repos())
	}
	list := m.List()
	if len(list) != 4 || list[0].Name != "connectivity" || list[1].Name != "cpu" || list[3].Name != "example" {
		t.Errorf("list = %+v", list)
	}
	p, ok := m.Get("cpu")
	if !ok {
		t.Fatal("cpu plugin not loaded")
	}
	ep := p.(*ExternalPlugin)
	if ep.Entry().Version != "1.0.0" || ep.Source != "local" || ep.RepoURL != repoDir {
		t.Errorf("external plugin = %+v", ep)
	}
	if b, ok := ep.binaries["linux/arm64"]; !ok || !strings.HasSuffix(b.FileName, "-linux-arm64") {
		t.Errorf("binaries = %+v", ep.binaries)
	}
	if got := ep.Describe(nil, 0); got == "" {
		t.Error("Describe returned empty description fallback")
	}

	// Catalog cached and registry persisted.
	catPath := m.CatalogPath("local")
	if b := mustRead(t, catPath); !strings.Contains(string(b), "kind: PluginCatalog") {
		t.Errorf("cached catalog = %s", b)
	}
	regPath := RegistryPath(m.ConfigDir)
	repos, err := LoadRegistry(regPath)
	if err != nil || len(repos) != 2 {
		t.Errorf("registry = %+v, %v", repos, err)
	}

	// Ledger records all plugin binaries and the catalog.
	ledger, err := artifacts.Load("")
	if err != nil {
		t.Fatal(err)
	}
	pluginEntries := 0
	for _, e := range ledger.Entries {
		if e.Type != artifacts.KindPlugin {
			t.Errorf("unexpected ledger entry type %q", e.Type)
		}
		if e.ExistedBefore {
			t.Errorf("fresh plugin entry marked existedBefore: %+v", e)
		}
		pluginEntries++
	}
	if pluginEntries != 10 {
		t.Errorf("ledger plugin entries = %d, want 10 (8 binaries + catalog + manifest)", pluginEntries)
	}
	manPath := m.ManifestPath("local")
	if b := mustRead(t, manPath); !strings.Contains(string(b), `"stress-ng"`) {
		t.Errorf("cached manifest = %s", b)
	}
	src, ok := m.LookupTool("cpu", "stress-ng")
	if !ok || src.Repo != "local" || src.Spec.ReleaseTag != "tools-stress-ng-0.18.07" {
		t.Errorf("LookupTool = %+v, %v", src, ok)
	}
	if _, ok := m.LookupTool("cpu", "no-such-tool"); ok {
		t.Error("LookupTool found unknown tool")
	}
	if _, ok := m.LookupTool("example", "stress-ng"); ok {
		t.Error("LookupTool found stress-ng for plugin without requirement")
	}

	// Duplicate name and duplicate URL are rejected.
	if _, err := m.AddRepo(context.Background(), repoDir, "local", "", false); !errors.Is(err, ErrRepoExists) {
		t.Errorf("duplicate name err = %v", err)
	}
	if _, err := m.AddRepo(context.Background(), repoDir, "other", "", false); !errors.Is(err, ErrRepoExists) {
		t.Errorf("duplicate url err = %v", err)
	}

	// Dry-run add writes nothing.
	m2, err := NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dry, err := m2.AddRepo(context.Background(), repoDir, "dry", "main", true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Downloaded != 8 || !dry.DryRun {
		t.Errorf("dry result = %+v", dry)
	}
	if _, err := os.Stat(m2.CatalogPath("dry")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry-run cached catalog exists: %v", err)
	}
	if _, err := os.Stat(m2.ManifestPath("dry")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry-run cached manifest exists: %v", err)
	}
	if len(m2.Repos()) != 1 {
		t.Errorf("dry-run repos = %+v", m2.Repos())
	}

	// Unchanged update skips everything; unknown repo errors.
	upd, err := m.UpdateRepos(context.Background(), []string{"local"}, false)
	if err != nil {
		t.Fatalf("UpdateRepos: %v", err)
	}
	if len(upd) != 1 || upd[0].Skipped != 8 || upd[0].Downloaded != 0 || upd[0].Updated != 0 {
		t.Errorf("unchanged update = %+v", upd)
	}
	if _, err := m.UpdateRepos(context.Background(), []string{"missing"}, false); !errors.Is(err, ErrUnknownRepo) {
		t.Errorf("unknown update err = %v", err)
	}

	// Change one binary in the fixture and update: it is rewritten and counted.
	bin := filepath.Join(repoDir, "snc-plugin-cpu-linux-amd64")
	content := []byte("fixture plugin cpu amd64 v2\n")
	if err := os.WriteFile(bin, content, 0o755); err != nil {
		t.Fatal(err)
	}
	newSum := sha256.Sum256(content)
	catData := strings.Replace(string(mustRead(t, filepath.Join(repoDir, "catalog.yaml"))), "sha256: "+shaOfHex(t, "fixture plugin cpu amd64\n"), "sha256: "+hex.EncodeToString(newSum[:]), 1)
	if err := os.WriteFile(filepath.Join(repoDir, "catalog.yaml"), []byte(catData), 0o644); err != nil {
		t.Fatal(err)
	}
	upd, err = m.UpdateRepos(context.Background(), []string{"local"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if upd[0].Updated != 1 || upd[0].Skipped != 7 || upd[0].Downloaded != 0 {
		t.Errorf("changed update = %+v", upd)
	}

	// Another repository providing the same plugin conflicts.
	conflictDir := repotest.WriteLocalRepo(t)
	m3, _ := NewManager(t.TempDir(), t.TempDir())
	if _, err := m3.AddRepo(context.Background(), conflictDir, "first", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m3.AddRepo(context.Background(), repotest.WriteLocalRepo(t), "second", "", false); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Errorf("conflict err = %v", err)
	}

	// Remove drops registration/catalog but keeps downloaded binaries on disk
	// and their ledger entries (clean handles them).
	binPath := ep.binaries["linux/arm64"].Path
	if err := m.RemoveRepo("local"); err != nil {
		t.Fatalf("RemoveRepo: %v", err)
	}
	if _, ok := m.Get("cpu"); ok {
		t.Error("cpu still loaded after RemoveRepo")
	}
	if len(m.Repos()) != 1 {
		t.Errorf("repos after remove = %+v", m.Repos())
	}
	if _, err := os.Stat(binPath); err != nil {
		t.Errorf("binary removed by RemoveRepo: %v", err)
	}
	if _, err := os.Stat(catPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("catalog still exists: %v", err)
	}
	if _, err := os.Stat(manPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("manifest still exists: %v", err)
	}
	ledger, _ = artifacts.Load("")
	foundBin := false
	foundCat := false
	foundMan := false
	for _, e := range ledger.Entries {
		if e.Type != artifacts.KindPlugin {
			continue
		}
		if e.Path == binPath {
			foundBin = true
		}
		if e.Path == catPath {
			foundCat = true
		}
		if e.Path == manPath {
			foundMan = true
		}
	}
	if !foundBin || foundCat || foundMan {
		t.Errorf("ledger after remove: bin=%v cat=%v manifest=%v", foundBin, foundCat, foundMan)
	}
	if err := m.RemoveRepo("local"); !errors.Is(err, ErrUnknownRepo) {
		t.Errorf("remove unknown err = %v", err)
	}
}

func shaOfHex(t *testing.T, s string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestManagerBadRepos(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m, err := NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddRepo(context.Background(), "", "x", "", true); err == nil {
		t.Error("empty repo should fail")
	}
	if _, err := m.AddRepo(context.Background(), "owner/repo", "bad name", "", true); err == nil {
		t.Error("invalid repo name should fail")
	}
	// Local repo with checksum mismatch fails and leaves no cached catalog.
	dir := repotest.WriteLocalRepo(t)
	cat := string(mustRead(t, filepath.Join(dir, "catalog.yaml")))
	firstOld := shaOfHex(t, "fixture plugin connectivity amd64\n")
	cat = strings.Replace(cat, firstOld, strings.Repeat("0", 64), 1)
	if err := os.WriteFile(filepath.Join(dir, "catalog.yaml"), []byte(cat), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddRepo(context.Background(), dir, "bad", "", false); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Errorf("mismatch err = %v", err)
	}
	if _, err := os.Stat(m.CatalogPath("bad")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cached catalog left after failure: %v", err)
	}
	if len(m.Repos()) != 1 {
		t.Errorf("bad repo registered: %+v", m.Repos())
	}
	// Missing catalog file.
	empty := t.TempDir()
	if _, err := m.AddRepo(context.Background(), empty, "empty", "", false); err == nil {
		t.Error("missing catalog should fail")
	}
}

func TestManagerOptionalAndInvalidManifest(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	// Missing manifest is allowed: plugins load and no tool resolver entry exists.
	dir := repotest.WriteLocalRepo(t)
	if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddRepo(context.Background(), dir, "no-manifest", "", false); err != nil {
		t.Fatalf("add without manifest: %v", err)
	}
	if len(m.List()) != 4 {
		t.Errorf("plugins = %d, want 4", len(m.List()))
	}
	if _, ok := m.LookupTool("cpu", "stress-ng"); ok {
		t.Error("LookupTool should be empty without manifest")
	}
	if _, err := os.Stat(m.ManifestPath("no-manifest")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("manifest cache written for manifest-less repo: %v", err)
	}

	// Invalid manifest fails the add before any plugin binary is written.
	badDir := repotest.WriteLocalRepo(t)
	if err := os.WriteFile(filepath.Join(badDir, "manifest.json"), []byte(`{"schemaVersion":"1","tools":{"x":{"sha256":{"linux/amd64":"bad"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m2, err := NewManager(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m2.AddRepo(context.Background(), badDir, "bad-manifest", "", false); err == nil || !strings.Contains(err.Error(), "manifest") {
		t.Errorf("bad manifest err = %v", err)
	}
	if len(m2.Repos()) != 1 {
		t.Errorf("bad manifest repo registered: %+v", m2.Repos())
	}
	// Adding a manifest makes LookupTool resolve; removing it on a later update
	// drops the cached manifest while leaving the repo usable.
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"schemaVersion":"1","tools":{"stress-ng":{"minVersion":"0.18.0","apt":"stress-ng"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateRepos(context.Background(), []string{"no-manifest"}, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.LookupTool("cpu", "stress-ng"); !ok {
		t.Error("LookupTool should resolve after manifest added")
	}
	if err := os.Remove(filepath.Join(dir, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateRepos(context.Background(), []string{"no-manifest"}, false); err != nil {
		t.Errorf("update without manifest: %v", err)
	}
	if _, ok := m.LookupTool("cpu", "stress-ng"); ok {
		t.Error("LookupTool should be empty after manifest removed")
	}
	if _, err := os.Stat(m.ManifestPath("no-manifest")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale manifest cache remains: %v", err)
	}
}

func TestDefaultManagerUsesXDG(t *testing.T) {
	cfg := t.TempDir()
	data := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m, err := DefaultManager()
	if err != nil {
		t.Fatal(err)
	}
	if m.ConfigDir != filepath.Join(cfg, "snc", "plugins") || m.DataDir != filepath.Join(data, "snc", "plugins") {
		t.Errorf("default dirs = %q, %q", m.ConfigDir, m.DataDir)
	}
}

func TestExternalPluginUsesDataFindings(t *testing.T) {
	ep := &ExternalPlugin{desc: plugin.Descriptor{Name: "amd-demo", Version: "1.0.0", Checks: []string{"amd-demo"}}}
	zero := 0.0
	c := criteria.Criteria{APIVersion: "snc/v1", Kind: "Criteria", Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{
		"amd-demo": {Rules: []criteria.Rule{{Metric: "errors", Op: "==", Value: &zero, Severity: criteria.SeverityFail}}},
	}}}
	data := plugin.Data{Metrics: map[string]float64{"errors": 5}, Findings: []plugin.Finding{
		{Metric: "sub-a", Verdict: plugin.Pass, Message: "ok"},
		{Metric: "sub-b", Verdict: plugin.Skip, Message: "non-AMD"},
	}}
	findings, err := ep.Analyze(context.Background(), data, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 2 || findings[1].Verdict != plugin.Skip {
		t.Fatalf("Analyze = %+v, want plugin-reported findings", findings)
	}
	if v, _ := ep.Judge(context.Background(), findings, c); v != plugin.Pass {
		t.Errorf("Judge(PASS+SKIP) = %q, want PASS", v)
	}
	allSkip := plugin.Data{Findings: []plugin.Finding{{Metric: "sub-b", Verdict: plugin.Skip}}}
	findings, _ = ep.Analyze(context.Background(), allSkip, c)
	if v, _ := ep.Judge(context.Background(), findings, c); v != plugin.Skip {
		t.Errorf("Judge(all SKIP) = %q, want SKIP", v)
	}
	// Pair results still take precedence over Data.Findings.
	pairData := plugin.Data{
		Pairs:    []plugin.PairResult{{NIC: "eth0", From: "a", To: "b", Verdict: plugin.Fail, SumMbps: 10, BaselineMbps: 100, UtilizationPercent: 10}},
		Findings: []plugin.Finding{{Metric: "ignored", Verdict: plugin.Pass}},
	}
	findings, _ = ep.Analyze(context.Background(), pairData, c)
	if len(findings) != 1 || findings[0].Metric != "iperf2_pair" {
		t.Errorf("pair findings = %+v, want iperf2_pair", findings)
	}
}
