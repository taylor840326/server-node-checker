// Package repotest builds local plugin repository fixtures for tests.
package repotest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fixturePlugin struct {
	name, category, description string
	order                       int
	defaultCriteria             string
	requirements                string
	defaults                    string
}

var fixturePlugins = []fixturePlugin{
	{name: "connectivity", category: "preflight", description: "Node connectivity preflight", order: 10},
	{name: "cpu", category: "cpu", description: "CPU saturation stress check using stress-ng", order: 20,
		defaults:     "    defaults:\n      fast:\n        defaultDuration: 1h\n      durable:\n        defaultDuration: 24h\n",
		requirements: "    requirements:\n      - name: stress-ng\n        minVersion: 0.18.0\n        platforms: [linux/amd64, linux/arm64]\n        apt: stress-ng\n        dnf: stress-ng\n",
		defaultCriteria: `    defaultCriteria:
      apiVersion: snc/v1
      kind: Criteria
      spec:
        checks:
          cpu:
            missing: error
            rules:
              - metric: compute_errors
                op: "=="
                value: 0
                severity: FAIL
              - metric: exit_code
                op: "=="
                value: 0
                severity: FAIL
              - metric: cpu_busy_percent
                op: ">="
                value: 95
                severity: WARN
`},
	{name: "memory", category: "memory", description: "Memory saturation stress check using stress-ng", order: 30,
		defaults:     "    defaults:\n      fast:\n        defaultDuration: 1h\n      durable:\n        defaultDuration: 24h\n",
		requirements: "    requirements:\n      - name: stress-ng\n        minVersion: 0.18.0\n        platforms: [linux/amd64, linux/arm64]\n        apt: stress-ng\n        dnf: stress-ng\n",
		defaultCriteria: `    defaultCriteria:
      apiVersion: snc/v1
      kind: Criteria
      spec:
        checks:
          memory:
            missing: error
            rules:
              - metric: compute_errors
                op: "=="
                value: 0
                severity: FAIL
              - metric: oom_events
                op: "=="
                value: 0
                severity: FAIL
              - metric: exit_code
                op: "=="
                value: 0
                severity: FAIL
              - metric: peak_mem_percent
                op: ">="
                value: 90
                severity: FAIL
`},
	{name: "example", category: "example", description: "Example plugin template", order: 900},
}

// WriteLocalRepo writes a valid local plugin repository fixture into a new
// temp directory and returns its path. If names is empty all fixture plugins
// are included; otherwise only those names. Platforms defaults to linux/amd64
// and linux/arm64.
func WriteLocalRepo(t testing.TB, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	return WriteLocalRepoAt(t, dir, names...)
}

// WriteLocalRepoAt writes the fixture repository into dir, replacing existing files.
func WriteLocalRepoAt(t testing.TB, dir string, names ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	include := map[string]bool{}
	for _, n := range names {
		include[n] = true
	}
	selected := make([]fixturePlugin, 0, len(fixturePlugins))
	for _, fp := range fixturePlugins {
		if len(include) == 0 || include[fp.name] {
			selected = append(selected, fp)
		}
	}
	var b strings.Builder
	b.WriteString("apiVersion: snc/v1\nkind: PluginCatalog\nprotocolVersion: 1\nminSncVersion: v0.3.0\nreleaseTag: plugins-v0.1.0\nplugins:\n")
	for _, fp := range selected {
		assets := map[string]string{}
		for _, arch := range []string{"amd64", "arm64"} {
			file := fmt.Sprintf("snc-plugin-%s-linux-%s", fp.name, arch)
			content := fmt.Sprintf("fixture plugin %s %s\n", fp.name, arch)
			sum := sha256.Sum256([]byte(content))
			if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o755); err != nil {
				t.Fatal(err)
			}
			assets["linux/"+arch] = file + "\x00" + hex.EncodeToString(sum[:])
		}
		fmt.Fprintf(&b, "  - name: %s\n    category: %s\n    version: 1.0.0\n    description: %s\n    checks: [%s]\n    order: %d\n",
			fp.name, fp.category, fp.description, fp.name, fp.order)
		b.WriteString(fp.defaults)
		b.WriteString(fp.requirements)
		b.WriteString(fp.defaultCriteria)
		b.WriteString("    platforms: [linux/amd64, linux/arm64]\n    assets:\n")
		for _, arch := range []string{"amd64", "arm64"} {
			file, sum, _ := strings.Cut(assets["linux/"+arch], "\x00")
			fmt.Fprintf(&b, "      linux/%s:\n        file: %s\n        sha256: %s\n", arch, file, sum)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog.yaml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "schemaVersion": "1",
  "tools": {
    "stress-ng": {
      "minVersion": "0.18.0",
      "repo": "taylor840326/server-node-checker-plugins",
      "releaseTag": "tools-stress-ng-0.18.07",
      "assets": {
        "linux/amd64": "stress-ng-linux-amd64",
        "linux/arm64": "stress-ng-linux-arm64"
      },
      "sha256": {
        "linux/amd64": "29c72424430cb57877cfdc5ee46aaca65d42621b967be50c72e764b58b95c5ac",
        "linux/arm64": "3d9ce93ba725bf43601d3bf2c40daf289b13968bf532bfad9e111140007f5ba2"
      },
      "apt": "stress-ng",
      "dnf": "stress-ng"
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}
