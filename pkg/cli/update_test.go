package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/taylor840326/server-node-checker/pkg/updatecheck"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	data, _ := io.ReadAll(r)
	r.Close()
	return string(data)
}

func TestVersionCheckAndUpgradeMutuallyExclusive(t *testing.T) {
	err := runCLI("version", "--check", "--upgrade")
	if code := exitCodeOf(t, err); code != 2 {
		t.Fatalf("exit code=%d want 2 (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("error=%q", err.Error())
	}
}

func TestVersionCheckHumanAndJSON(t *testing.T) {
	oldCheck := checkForUpdate
	t.Cleanup(func() { checkForUpdate = oldCheck })
	var gotForce bool
	checkForUpdate = func(_ context.Context, current string, force bool) (updatecheck.Result, error) {
		gotForce = force
		return updatecheck.Result{
			CurrentVersion:  current,
			LatestVersion:   "v9.9.9",
			UpdateAvailable: true,
			ReleaseURL:      "https://example.test/releases/v9.9.9",
			CheckedAt:       "2026-12-31T00:00:00Z",
			Source:          "network",
		}, nil
	}

	out, err := captureStdout(t, func() error { return runCLI("version", "--check") })
	if err != nil {
		t.Fatalf("version --check: %v", err)
	}
	if !gotForce {
		t.Errorf("--check must force a network check")
	}
	for _, want := range []string{"latest release: v9.9.9", "update available: v9.9.9", "snc version --upgrade", "https://example.test/releases/v9.9.9"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	out, err = captureStdout(t, func() error { return runCLI("version", "--check", "--json") })
	if err != nil {
		t.Fatalf("version --check --json: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if v["version"] != version.Version || v["latestVersion"] != "v9.9.9" || v["updateAvailable"] != true {
		t.Errorf("unexpected JSON fields: %v", v)
	}
	if v["releaseUrl"] != "https://example.test/releases/v9.9.9" || v["source"] != "network" {
		t.Errorf("missing release metadata: %v", v)
	}
}

func TestVersionCheckUpToDate(t *testing.T) {
	oldCheck := checkForUpdate
	t.Cleanup(func() { checkForUpdate = oldCheck })
	checkForUpdate = func(_ context.Context, current string, _ bool) (updatecheck.Result, error) {
		return updatecheck.Result{CurrentVersion: current, LatestVersion: current, Source: "network"}, nil
	}
	out, err := captureStdout(t, func() error { return runCLI("version", "--check") })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "snc is up to date") || strings.Contains(out, "update available") {
		t.Errorf("unexpected up-to-date output:\n%s", out)
	}
}

func TestVersionCheckError(t *testing.T) {
	oldCheck := checkForUpdate
	t.Cleanup(func() { checkForUpdate = oldCheck })
	checkForUpdate = func(context.Context, string, bool) (updatecheck.Result, error) {
		return updatecheck.Result{}, errors.New("boom")
	}
	_, err := captureStdout(t, func() error { return runCLI("version", "--check") })
	if code := exitCodeOf(t, err); code != 1 {
		t.Fatalf("exit code=%d want 1 (err=%v)", code, err)
	}
}

func TestVersionUpgradeHuman(t *testing.T) {
	oldUpgrade := upgradeToLatest
	t.Cleanup(func() { upgradeToLatest = oldUpgrade })
	upgradeToLatest = func(_ context.Context, current string) (updatecheck.UpgradeResult, error) {
		return updatecheck.UpgradeResult{
			Result: updatecheck.Result{
				CurrentVersion:  current,
				LatestVersion:   "v9.9.9",
				UpdateAvailable: true,
				ReleaseURL:      "https://example.test/releases/v9.9.9",
			},
			Upgraded:    true,
			InstallPath: "/usr/local/bin/snc",
		}, nil
	}
	out, err := captureStdout(t, func() error { return runCLI("version", "--upgrade") })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"latest release: v9.9.9", "upgraded:", "v9.9.9", "/usr/local/bin/snc"} {
		if !strings.Contains(out, want) {
			t.Errorf("upgrade output missing %q:\n%s", want, out)
		}
	}

	out, err = captureStdout(t, func() error { return runCLI("version", "--upgrade", "--json") })
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if v["upgraded"] != true || v["installPath"] != "/usr/local/bin/snc" || v["latestVersion"] != "v9.9.9" {
		t.Errorf("unexpected upgrade JSON: %v", v)
	}
}

func TestVersionUpgradeAlreadyLatest(t *testing.T) {
	oldUpgrade := upgradeToLatest
	t.Cleanup(func() { upgradeToLatest = oldUpgrade })
	upgradeToLatest = func(_ context.Context, current string) (updatecheck.UpgradeResult, error) {
		return updatecheck.UpgradeResult{Result: updatecheck.Result{CurrentVersion: current, LatestVersion: current}}, nil
	}
	out, err := captureStdout(t, func() error { return runCLI("version", "--upgrade") })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "already up to date") || strings.Contains(out, "upgraded:") {
		t.Errorf("unexpected output:\n%s", out)
	}
	out, err = captureStdout(t, func() error { return runCLI("version", "--upgrade", "--json") })
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if _, ok := v["upgraded"]; ok {
		t.Errorf("upgraded should be omitted when nothing was installed: %v", v)
	}
	if v["updateAvailable"] != false {
		t.Errorf("updateAvailable=%v want false", v["updateAvailable"])
	}
}

func TestVersionUpgradeError(t *testing.T) {
	oldUpgrade := upgradeToLatest
	t.Cleanup(func() { upgradeToLatest = oldUpgrade })
	upgradeToLatest = func(context.Context, string) (updatecheck.UpgradeResult, error) {
		return updatecheck.UpgradeResult{}, errors.New("checksum mismatch")
	}
	_, err := captureStdout(t, func() error { return runCLI("version", "--upgrade") })
	if code := exitCodeOf(t, err); code != 1 || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("exit=%d err=%v", code, err)
	}
}

func TestAutoNoticeRequested(t *testing.T) {
	cases := map[string]bool{
		"bare":             false,
		"root version tag": false,
		"version":          true,
		"check":            true,
		"plugins list":     true,
		"help":             false,
		"completion":       false,
		"__complete":       false,
		"help flag":        false,
	}
	args := map[string][]string{
		"bare":             {"snc"},
		"root version tag": {"snc", "--version"},
		"version":          {"snc", "version"},
		"check":            {"snc", "check", "--scenario", "example"},
		"plugins list":     {"snc", "plugins", "list"},
		"help":             {"snc", "help"},
		"completion":       {"snc", "completion", "bash"},
		"__complete":       {"snc", "__complete", "x"},
		"help flag":        {"snc", "check", "--help"},
	}
	for name, want := range cases {
		if got := autoNoticeRequested(args[name]); got != want {
			t.Errorf("%s: autoNoticeRequested=%v want %v", name, got, want)
		}
	}
}

func TestMaybeNotifyUpdate(t *testing.T) {
	oldCheck, oldTTY, oldArgs := checkForUpdate, stderrIsTerminal, os.Args
	t.Cleanup(func() { checkForUpdate, stderrIsTerminal, os.Args = oldCheck, oldTTY, oldArgs })
	t.Setenv("SNC_NO_UPDATE_CHECK", "")
	stderrIsTerminal = func() bool { return true }
	os.Args = []string{"snc", "version"}
	var gotForce *bool
	checkForUpdate = func(_ context.Context, current string, force bool) (updatecheck.Result, error) {
		gotForce = &force
		return updatecheck.Result{CurrentVersion: current, LatestVersion: "v9.9.9", UpdateAvailable: true, ReleaseURL: "https://example.test/r"}, nil
	}
	newRoot := func() *cobra.Command { return NewRootCmd() }

	// Interactive: one notice line on stderr, using the cached (non-forced) path.
	out := captureStderr(t, func() { maybeNotifyUpdate(newRoot()) })
	if !strings.Contains(out, "new version v9.9.9") || !strings.Contains(out, "snc version --upgrade") {
		t.Errorf("notice=%q", out)
	}
	if gotForce == nil || *gotForce {
		t.Errorf("automatic notice must use force=false (got %v)", gotForce)
	}

	// Already checked explicitly (e.g. `version --check`): no duplicate notice.
	root := newRoot()
	root.Annotations[annotationUpdateChecked] = "true"
	if out := captureStderr(t, func() { maybeNotifyUpdate(root) }); out != "" {
		t.Errorf("unexpected notice after explicit check: %q", out)
	}

	// Non-TTY stderr: silent.
	stderrIsTerminal = func() bool { return false }
	if out := captureStderr(t, func() { maybeNotifyUpdate(newRoot()) }); out != "" {
		t.Errorf("unexpected notice on non-TTY: %q", out)
	}
	stderrIsTerminal = func() bool { return true }

	// Quiet: silent.
	root = newRoot()
	if err := root.PersistentFlags().Set("quiet", "true"); err != nil {
		t.Fatal(err)
	}
	if out := captureStderr(t, func() { maybeNotifyUpdate(root) }); out != "" {
		t.Errorf("unexpected notice with --quiet: %q", out)
	}

	// Disabled by environment.
	t.Setenv("SNC_NO_UPDATE_CHECK", "1")
	if out := captureStderr(t, func() { maybeNotifyUpdate(newRoot()) }); out != "" {
		t.Errorf("unexpected notice when disabled: %q", out)
	}
	t.Setenv("SNC_NO_UPDATE_CHECK", "")

	// Help requests never touch the network.
	os.Args = []string{"snc", "check", "--help"}
	called := false
	checkForUpdate = func(context.Context, string, bool) (updatecheck.Result, error) {
		called = true
		return updatecheck.Result{}, nil
	}
	if out := captureStderr(t, func() { maybeNotifyUpdate(newRoot()) }); out != "" || called {
		t.Errorf("help must not trigger a notice (called=%v out=%q)", called, out)
	}
}
