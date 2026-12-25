package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validScenario = `
apiVersion: snc/v1
kind: Scenario
metadata:
  name: example
  version: 1.0.0
  description: Example storage node pre-deployment hardware check
  minSncVersion: v0.1.0
spec:
  defaultProfile: fast
  profiles:
    fast:    { defaultDuration: 1h }
    durable: { defaultDuration: 24h }
  checks:
    - name: connectivity
      plugin: connectivity
    - name: cpu
      plugin: cpu
      profiles:
        fast:    { duration: 1h }
        durable: { duration: 24h }
      options:
        method: all
        workers: 0
    - name: memory
      plugin: memory
      enabled: true
      options:
        targetPercent: 90
    - name: later
      plugin: sysdisk
      enabled: false
`

func TestParseValid(t *testing.T) {
	sc, err := Parse([]byte(validScenario), filepath.Join(t.TempDir(), "scenario.yaml"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.Metadata.Name != "example" || sc.Spec.DefaultProfile != "fast" {
		t.Fatalf("unexpected scenario: %+v", sc.Metadata)
	}
	if len(sc.Spec.Checks) != 4 {
		t.Fatalf("want 4 checks, got %d", len(sc.Spec.Checks))
	}
	if !sc.Spec.Checks[0].IsEnabled() {
		t.Error("connectivity should default to enabled")
	}
	if sc.Spec.Checks[3].IsEnabled() {
		t.Error("later check should be disabled")
	}
	if got := sc.Spec.Checks[2].Profiles; len(got) != 0 {
		t.Errorf("memory should have no per-check profile override: %+v", got)
	}
}

func TestParseInvalid(t *testing.T) {
	cases := map[string]string{
		"bad apiVersion": strings.Replace(validScenario, "apiVersion: snc/v1", "apiVersion: v2", 1),
		"bad kind":       strings.Replace(validScenario, "kind: Scenario", "kind: Thing", 1),
		"unknown field":  strings.Replace(validScenario, "  defaultProfile: fast", "  defaultProfile: fast\n  bogus: 1", 1),
		"no name":        strings.Replace(validScenario, "  name: example\n", "", 1),
		"no version":     strings.Replace(validScenario, "  version: 1.0.0\n", "", 1),
		"no profiles": strings.Replace(validScenario,
			"  profiles:\n    fast:    { defaultDuration: 1h }\n    durable: { defaultDuration: 24h }\n", "  profiles: {}\n", 1),
		"default profile undefined": strings.Replace(validScenario, "defaultProfile: fast", "defaultProfile: nope", 1),
		"bad duration":              strings.Replace(validScenario, "fast:    { defaultDuration: 1h }", "fast:    { defaultDuration: 9999h }", 1),
		"duplicate check": strings.Replace(validScenario,
			"- name: connectivity\n      plugin: connectivity", "- name: connectivity\n      plugin: connectivity\n    - name: connectivity\n      plugin: cpu", 1),
		"unknown check profile": strings.Replace(validScenario,
			"      profiles:\n        fast:    { duration: 1h }\n        durable: { duration: 24h }", "      profiles:\n        slow:    { duration: 1h }", 1),
		"missing plugin":      strings.Replace(validScenario, "plugin: cpu", "plugin: \"\"", 1),
		"no checks":           strings.Replace(validScenario, "  checks:\n", "  checks: []\n  unused:\n", 1),
		"min version too new": strings.Replace(validScenario, "minSncVersion: v0.1.0", "minSncVersion: v9.9.9", 1),
	}
	for name, doc := range cases {
		if _, err := Parse([]byte(doc), filepath.Join(t.TempDir(), "scenario.yaml")); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestCheckMinVersion(t *testing.T) {
	if err := CheckMinVersion("v0.1.0", "v0.1.0"); err != nil {
		t.Errorf("equal versions should pass: %v", err)
	}
	if err := CheckMinVersion("v0.2.0", "v0.1.0"); err == nil {
		t.Error("newer requirement should fail")
	}
	if err := CheckMinVersion("v0.1.0", "v0.2.0"); err != nil {
		t.Errorf("older requirement should pass: %v", err)
	}
	if err := CheckMinVersion("v0.1.0", "v0.1.0-dev"); err != nil {
		t.Errorf("dev build sorts as its numeric prefix: %v", err)
	}
	if err := CheckMinVersion("not-a-version", "v0.1.0"); err == nil {
		t.Error("invalid requirement should fail")
	}
}

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"30m", 30 * time.Minute},
		{"1h", time.Hour},
		{"1h30m", 90 * time.Minute},
		{"24h", 24 * time.Hour},
		{"2d", 48 * time.Hour},
		{"2d12h", 60 * time.Hour},
		{" 90s ", 90 * time.Second},
		{"168h", 168 * time.Hour},
	}
	for _, c := range cases {
		got, err := ParseDuration(c.in)
		if err != nil {
			t.Errorf("ParseDuration(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseDuration(%q) = %s, want %s", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"", "0m", "-1h", "abc", "1x", "d", "1.5d", "30"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Errorf("ParseDuration(%q): expected error", bad)
		}
	}
}

func TestValidateDuration(t *testing.T) {
	if err := ValidateDuration(time.Minute); err != nil {
		t.Errorf("1m should be valid: %v", err)
	}
	if err := ValidateDuration(168 * time.Hour); err != nil {
		t.Errorf("168h should be valid: %v", err)
	}
	if err := ValidateDuration(59 * time.Second); err == nil {
		t.Error("59s should be rejected")
	}
	if err := ValidateDuration(169 * time.Hour); err == nil {
		t.Error("169h should be rejected")
	}
}

func TestFormatDuration(t *testing.T) {
	if got := FormatDuration(48 * time.Hour); got != "2d" {
		t.Errorf("FormatDuration(48h) = %q", got)
	}
	if got := FormatDuration(90 * time.Minute); got != "1h30m0s" {
		t.Errorf("FormatDuration(90m) = %q", got)
	}
}

func writeScenarioTree(t *testing.T, dir, name string) string {
	t.Helper()
	d := filepath.Join(dir, name)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "scenario.yaml")
	if err := os.WriteFile(p, []byte(validScenario), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResolveByNameAndPath(t *testing.T) {
	dir := t.TempDir()
	want := writeScenarioTree(t, dir, "example")

	got, searched, err := Resolve("example", dir)
	if err != nil {
		t.Fatalf("Resolve by name: %v", err)
	}
	if got != want {
		t.Errorf("Resolve = %q, want %q (searched %v)", got, want, searched)
	}

	// Direct file path.
	got, _, err = Resolve(want, "")
	if err != nil || got != want {
		t.Errorf("Resolve by path = %q, %v; want %q", got, err, want)
	}

	// Missing name should list searched candidates.
	if _, _, err := Resolve("missing", dir); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("Resolve(missing) error = %v", err)
	}
	// Missing file path.
	if _, _, err := Resolve(filepath.Join(dir, "nope.yaml"), ""); err == nil {
		t.Error("Resolve(missing file) should fail")
	}
	if _, _, err := Resolve("", ""); err == nil {
		t.Error("empty name should fail")
	}
}

func TestListLocal(t *testing.T) {
	dir := t.TempDir()
	writeScenarioTree(t, dir, "example")
	// Flat layout <name>.yaml
	flat := filepath.Join(dir, "flat.yaml")
	flatDoc := strings.Replace(validScenario, "name: example", "name: flat", 1)
	if err := os.WriteFile(flat, []byte(flatDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := ListLocal(dir)
	if err != nil {
		t.Fatalf("ListLocal: %v", err)
	}
	names := map[string]LocalEntry{}
	for _, e := range entries {
		names[e.Name] = e
	}
	if _, ok := names["example"]; !ok {
		t.Errorf("example not listed: %+v", entries)
	}
	if _, ok := names["flat"]; !ok {
		t.Errorf("flat not listed: %+v", entries)
	}
}
