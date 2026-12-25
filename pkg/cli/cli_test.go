package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/taylor840326/server-node-checker/plugins/connectivity"
	_ "github.com/taylor840326/server-node-checker/plugins/cpu"
	_ "github.com/taylor840326/server-node-checker/plugins/memory"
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
	out, err := captureStdout(t, func() error { return runCLI("plugins", "list", "--deps", "--json") })
	if err != nil {
		t.Fatalf("plugins list: %v", err)
	}
	for _, name := range []string{"connectivity", "cpu", "memory", "stress-ng"} {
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
