package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/pluginrepo/repotest"
)

func runCLI(args ...string) error {
	root := NewRootCmd()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = old
	data, _ := io.ReadAll(r)
	r.Close()
	return string(data), runErr
}

func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	return -1
}

func setupPluginRepo(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	repoDir := repotest.WriteLocalRepo(t)
	if _, err := captureStdout(t, func() error {
		return runCLI("plugins", "add", repoDir, "--name", "local", "--yes")
	}); err != nil {
		t.Fatalf("plugins add: %v", err)
	}
}

func TestVersionJSON(t *testing.T) {
	out, err := captureStdout(t, func() error { return runCLI("version", "--json") })
	if err != nil {
		t.Fatalf("version --json: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if v["version"] == "" || v["version"] == nil {
		t.Errorf("version missing: %v", v)
	}
}

func TestPluginsListJSON(t *testing.T) {
	setupPluginRepo(t)
	out, err := captureStdout(t, func() error { return runCLI("plugins", "list", "--deps", "--json") })
	if err != nil {
		t.Fatalf("plugins list: %v", err)
	}
	for _, name := range []string{"connectivity", "cpu", "memory", "stress-ng", "source", "local"} {
		if !strings.Contains(out, name) {
			t.Errorf("plugins list missing %q: %s", name, out)
		}
	}
}

func TestCheckValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing scenario", []string{"check"}, "--scenario is required"},
		{"mutually exclusive skip/only", []string{"check", "-s", "x", "--skip-check", "a", "--only-check", "b"}, "mutually exclusive"},
		{"install-deps needs yes", []string{"check", "-s", "x", "--install-deps"}, "--install-deps requires --yes"},
		{"bad report format", []string{"check", "-s", "x", "--report-format", "yaml"}, "invalid report format"},
		{"bad duration range", []string{"check", "-s", "x", "--duration", "999h"}, "out of range"},
		{"bad duration format", []string{"check", "-s", "x", "--duration", "abc"}, "invalid --duration"},
		{"verbose and quiet", []string{"-v", "-q", "version"}, "mutually exclusive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := runCLI(c.args...)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), c.want)
			}
			if code := exitCodeOf(t, err); code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
		})
	}
}

func TestCheckDryRun(t *testing.T) {
	setupPluginRepo(t)
	dir := t.TempDir()
	scPath := filepath.Join(dir, "mini.yaml")
	const yaml = `apiVersion: snc/v1
kind: Scenario
metadata:
  name: mini
  version: 1.0.0
spec:
  defaultProfile: fast
  profiles:
    fast:
      defaultDuration: 1h
  checks:
    - name: cpu
      plugin: cpu
`
	if err := os.WriteFile(scPath, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return runCLI("check", "-s", scPath, "--dry-run")
	})
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	for _, want := range []string{"mini", "dry-run", "stress-ng", "connectivity", "cpu"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, out)
		}
	}
}

func TestCheckDryRunUnknownScenario(t *testing.T) {
	_, err := captureStdout(t, func() error {
		return runCLI("check", "-s", "no-such-scenario", "--scenario-dir", t.TempDir(), "--dry-run")
	})
	if err == nil {
		t.Fatal("expected error for unknown scenario")
	}
	if code := exitCodeOf(t, err); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}

func TestCleanCLI(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	out, err := captureStdout(t, func() error {
		return runCLI("clean", "--dry-run", "--json", "--scenario-dir", t.TempDir())
	})
	if err != nil {
		t.Fatalf("clean --dry-run --json: %v", err)
	}
	var rep map[string]any
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if rep["schemaVersion"] != "1" || rep["dryRun"] != true {
		t.Errorf("unexpected report header: %v", rep)
	}
	if _, ok := rep["summary"]; !ok {
		t.Errorf("missing summary: %v", rep)
	}

	for _, args := range [][]string{
		{"clean", "--remote"},
		{"clean", "--config", "/tmp/nodes.yaml"},
	} {
		err := runCLI(args...)
		if err == nil {
			t.Fatalf("%v: expected usage error", args)
		}
		if code := exitCodeOf(t, err); code != 2 {
			t.Errorf("%v: exit = %d, want 2", args, code)
		}
	}
}

func TestCleanHelp(t *testing.T) {
	root := NewRootCmd()
	cmd, _, err := root.Find([]string{"clean"})
	if err != nil {
		t.Fatal(err)
	}
	flags := cmd.Flags()
	for _, name := range []string{
		"dry-run", "yes", "json", "force", "reports", "logs", "scenarios",
		"temp", "tools", "remote", "config", "scenario-dir",
	} {
		if flags.Lookup(name) == nil {
			t.Errorf("clean flag --%s is missing", name)
		}
	}
}

func TestPluginsRepoCommands(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	repoDir := repotest.WriteLocalRepo(t)

	// add (text output includes repo details and counts)
	out, err := captureStdout(t, func() error { return runCLI("plugins", "add", repoDir, "--name", "local", "--yes") })
	if err != nil {
		t.Fatalf("plugins add: %v", err)
	}
	if !strings.Contains(out, "repo local") || !strings.Contains(out, "downloaded=8") {
		t.Errorf("add output = %s", out)
	}
	// duplicate add → exit 1
	err = runCLI("plugins", "add", repoDir, "--name", "local", "--yes")
	if code := exitCodeOf(t, err); code != 1 {
		t.Errorf("duplicate add exit = %d, want 1 (err=%v)", code, err)
	}
	// list text shows source and repo URL
	out, err = captureStdout(t, func() error { return runCLI("plugins", "list", "--deps") })
	if err != nil {
		t.Fatalf("plugins list: %v", err)
	}
	if !strings.Contains(out, "local") || !strings.Contains(out, "stress-ng >= 0.18.0") {
		t.Errorf("list output = %s", out)
	}
	// dry-run update with JSON
	out, err = captureStdout(t, func() error { return runCLI("plugins", "update", "local", "--dry-run", "--json") })
	if err != nil {
		t.Fatalf("plugins update: %v", err)
	}
	var upd struct {
		SchemaVersion string `json:"schemaVersion"`
		Results       []struct {
			Name   string `json:"name"`
			DryRun bool   `json:"dryRun"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &upd); err != nil {
		t.Fatalf("update JSON: %v\n%s", err, out)
	}
	if upd.SchemaVersion != "1" || len(upd.Results) != 1 || !upd.Results[0].DryRun {
		t.Errorf("update JSON = %+v", upd)
	}
	// unknown repo → exit 1
	if err := runCLI("plugins", "update", "no-such"); exitCodeOf(t, err) != 1 {
		t.Errorf("unknown update exit = %d, want 1", exitCodeOf(t, err))
	}
	// remove keeps downloaded binaries and reports it
	out, err = captureStdout(t, func() error { return runCLI("plugins", "remove", "local", "--json") })
	if err != nil {
		t.Fatalf("plugins remove: %v", err)
	}
	if !strings.Contains(out, `"removed": "local"`) && !strings.Contains(out, `"removed":"local"`) {
		t.Errorf("remove output = %s", out)
	}
	// list no longer shows the repo's plugins
	out, err = captureStdout(t, func() error { return runCLI("plugins", "list", "--json") })
	if err != nil {
		t.Fatalf("list after remove: %v", err)
	}
	if strings.Contains(out, `"name": "cpu"`) {
		t.Errorf("cpu still listed after remove: %s", out)
	}
	// removing again → exit 1
	if err := runCLI("plugins", "remove", "local"); exitCodeOf(t, err) != 1 {
		t.Errorf("remove again exit = %d, want 1", exitCodeOf(t, err))
	}
	// missing args → Cobra argument validation error (Execute maps it to exit 2)
	if err := runCLI("plugins", "add"); err == nil {
		t.Error("add without args should return an error")
	}
	if err := runCLI("plugins", "remove"); err == nil {
		t.Error("remove without args should return an error")
	}
}
