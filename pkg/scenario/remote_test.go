package scenario

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRepo(t *testing.T) {
	cases := []struct {
		in         string
		wantKind   string
		wantOwner  string
		wantName   string
		wantBranch string
	}{
		{"taylor840326/server-node-scenarios", "github", "taylor840326", "server-node-scenarios", "main"},
		{"https://github.com/taylor840326/server-node-scenarios", "github", "taylor840326", "server-node-scenarios", "main"},
		{"https://github.com/taylor840326/server-node-scenarios.git", "github", "taylor840326", "server-node-scenarios", "main"},
		{"git@github.com:taylor840326/server-node-scenarios.git", "github", "taylor840326", "server-node-scenarios", "main"},
	}
	for _, c := range cases {
		r, err := ParseRepo(c.in)
		if err != nil {
			t.Errorf("ParseRepo(%q) error: %v", c.in, err)
			continue
		}
		if r.Kind != c.wantKind || r.Owner != c.wantOwner || r.Name != c.wantName || r.Branch != c.wantBranch {
			t.Errorf("ParseRepo(%q) = %+v", c.in, r)
		}
	}
	if _, err := ParseRepo("not a repo"); err == nil {
		t.Error("ParseRepo(invalid) should fail")
	}
	if _, err := ParseRepo("a/b/c"); err == nil {
		t.Error("ParseRepo(a/b/c) should fail")
	}
	dir := t.TempDir()
	if r, err := ParseRepo(dir); err != nil || r.Kind != "local" || r.Dir != dir {
		t.Errorf("ParseRepo(dir) = %+v, %v", r, err)
	}
	if r, err := ParseRepo("file://" + dir); err != nil || r.Kind != "local" || r.Dir != dir {
		t.Errorf("ParseRepo(file://) = %+v, %v", r, err)
	}
}

func TestRepoURLPrecedence(t *testing.T) {
	t.Setenv("SNC_SCENARIO_REPO", "envrepo/x")
	if got := RepoURL(""); got != "envrepo/x" {
		t.Errorf("RepoURL('') = %q, want env", got)
	}
	if got := RepoURL("flagrepo/y"); got != "flagrepo/y" {
		t.Errorf("RepoURL(flag) = %q, want flag", got)
	}
	t.Setenv("SNC_SCENARIO_REPO", "")
	if got := RepoURL(""); got != DefaultRepo {
		t.Errorf("RepoURL('') default = %q", got)
	}
}

func writeScenarioDir(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, "scenarios", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	scenarioYAML := `apiVersion: snc/v1
kind: Scenario
metadata:
  name: ` + name + `
  version: 1.0.0
spec:
  defaultProfile: fast
  profiles:
    fast:
      defaultDuration: 1m
  checks:
    - name: ` + name + `
      plugin: ` + name + `
      profiles:
        fast:
          duration: 1m
`
	criteriaYAML := `apiVersion: snc/v1
kind: Criteria
spec:
  checks:
    ` + name + `:
      missing: error
      rules:
        - metric: errors
          op: "=="
          value: 0
          severity: fail
`
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(scenarioYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "criteria-default.yaml"), []byte(criteriaYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.zh-CN.md"), []byte("# "+name+" 中文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteLocalFetchAndPull(t *testing.T) {
	repo := t.TempDir()
	writeScenarioDir(t, repo, "example")
	catalog := `apiVersion: snc/v1
kind: Catalog
scenarios:
  - name: example
    version: 1.0.0
    description: test scenario
    minSncVersion: v0.1.0
    path: scenarios/example/scenario.yaml
`
	if err := os.WriteFile(filepath.Join(repo, "catalog.yaml"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := ParseRepo(repo)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cat, raw, err := r.FetchCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Scenarios) != 1 || cat.Scenarios[0].Name != "example" || len(raw) == 0 {
		t.Errorf("FetchCatalog = %+v", cat)
	}

	target := filepath.Join(t.TempDir(), "scenarios")
	pulled, err := r.Pull(ctx, nil, target, false)
	if err != nil {
		t.Fatalf("Pull all: %v", err)
	}
	if len(pulled) != 1 || pulled[0] != "example" {
		t.Errorf("pulled = %v", pulled)
	}
	if _, err := os.Stat(filepath.Join(target, "example", "scenario.yaml")); err != nil {
		t.Errorf("pulled scenario missing: %v", err)
	}
	for _, f := range []string{"README.md", "README.zh-CN.md"} {
		if _, err := os.Stat(filepath.Join(target, "example", f)); err != nil {
			t.Errorf("pulled %s missing: %v", f, err)
		}
	}
	// Refuses to overwrite without force.
	if _, err := r.Pull(ctx, []string{"example"}, target, false); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("Pull without force error = %v", err)
	}
	if _, err := r.Pull(ctx, []string{"example"}, target, true); err != nil {
		t.Errorf("Pull with force: %v", err)
	}
	// Unknown scenario names are rejected.
	if _, err := r.Pull(ctx, []string{"nope"}, target, true); err == nil || !strings.Contains(err.Error(), "unknown scenario") {
		t.Errorf("Pull unknown error = %v", err)
	}
}

func TestRemoteLocalErrors(t *testing.T) {
	ctx := context.Background()
	empty := t.TempDir()
	r, _ := ParseRepo(empty)
	if _, _, err := r.FetchCatalog(ctx); err == nil {
		t.Error("FetchCatalog on empty dir should fail")
	}
	if _, err := r.Fetch(ctx, "missing.yaml"); err == nil {
		t.Error("Fetch missing file should fail")
	}

	// Catalog with no scenarios.
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "catalog.yaml"), []byte("apiVersion: snc/v1\nkind: Catalog\nscenarios: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ = ParseRepo(repo)
	if _, _, err := r.FetchCatalog(ctx); err == nil || !strings.Contains(err.Error(), "no scenarios") {
		t.Errorf("FetchCatalog empty error = %v", err)
	}

	// Malformed catalog.
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "catalog.yaml"), []byte("not: [valid: yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ = ParseRepo(bad)
	if _, _, err := r.FetchCatalog(ctx); err == nil {
		t.Error("FetchCatalog malformed YAML should fail")
	}

	// Unsafe catalog entry path.
	repo2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo2, "catalog.yaml"), []byte(`apiVersion: snc/v1
kind: Catalog
scenarios:
  - name: evil
    version: 1.0.0
    path: ../escape/scenario.yaml
`), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ = ParseRepo(repo2)
	if _, err := r.Pull(ctx, nil, t.TempDir(), true); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("Pull unsafe path error = %v", err)
	}
}
