package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/node"
)

var cleanNow = time.Now()

type cleanFixture struct {
	t        *testing.T
	root     string
	state    string
	ledger   string
	work     string
	scenario string
	tmp      string
}

func newCleanFixture(t *testing.T) *cleanFixture {
	t.Helper()
	root := t.TempDir()
	f := &cleanFixture{
		t:        t,
		root:     root,
		state:    filepath.Join(root, "state", "snc"),
		work:     filepath.Join(root, "work"),
		scenario: filepath.Join(root, "scenarios"),
		tmp:      filepath.Join(root, "tmp"),
	}
	f.ledger = filepath.Join(f.state, "artifacts.json")
	for _, d := range []string{f.state, f.work, f.scenario, f.tmp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *cleanFixture) opts(mut func(*CleanOptions)) *CleanOptions {
	o := &CleanOptions{
		StatePath:   f.ledger,
		WorkDir:     f.work,
		ScenarioDir: f.scenario,
		TempDir:     f.tmp,
		Now:         cleanNow,
	}
	if mut != nil {
		mut(o)
	}
	return o
}

func (f *cleanFixture) write(rel, content string) string {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *cleanFixture) record(e artifacts.Entry) {
	f.t.Helper()
	if err := artifacts.Record(f.ledger, e); err != nil {
		f.t.Fatalf("Record: %v", err)
	}
}

func parseCleanJSON(t *testing.T, out string) CleanReport {
	t.Helper()
	var rep CleanReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid clean JSON output: %v\n%s", err, out)
	}
	return rep
}

// resolveForCompare resolves symlinked parents (e.g. /var -> /private/var on
// macOS) so tests can compare recorded paths against t.TempDir paths.
func resolveForCompare(p string) string {
	c := filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(c); err == nil {
		return r
	}
	if d, err := filepath.EvalSymlinks(filepath.Dir(c)); err == nil {
		return filepath.Join(d, filepath.Base(c))
	}
	return c
}

func samePath(a, b string) bool {
	return resolveForCompare(a) == resolveForCompare(b)
}

func hasPath(items []CleanItem, path string) bool {
	for _, it := range items {
		if samePath(it.Path, path) {
			return true
		}
	}
	return false
}

func findItem(items []CleanItem, path string) (CleanItem, bool) {
	for _, it := range items {
		if samePath(it.Path, path) {
			return it, true
		}
	}
	return CleanItem{}, false
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestCleanNoYesAndDryRun(t *testing.T) {
	f := newCleanFixture(t)
	report := f.write("work/snc-example-20261225-100000.json", `{"schemaVersion":"1"}`)
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: report, RunID: "r1"})

	// Missing --yes prints a preview and exits 2 without deleting anything.
	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) { o.Out = &out; o.Err = &errw }))
	if code != 2 {
		t.Fatalf("missing --yes exit = %d, want 2 (stderr=%s)", code, errw.String())
	}
	if !strings.Contains(errw.String(), "without --yes") {
		t.Fatalf("stderr = %q", errw.String())
	}
	if !strings.Contains(out.String(), "snc clean (dry-run)") || !strings.Contains(out.String(), "remove  report") || !strings.Contains(out.String(), "would remove") {
		t.Fatalf("preview output = %q", out.String())
	}
	if !fileExists(report) {
		t.Fatal("file deleted without --yes")
	}

	// --dry-run exits 0 and deletes nothing.
	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f.opts(func(o *CleanOptions) { o.Out = &out; o.Err = &errw; o.DryRun = true }))
	if code != 0 {
		t.Fatalf("dry-run exit = %d (stderr=%s)", code, errw.String())
	}
	if !fileExists(report) {
		t.Fatal("file deleted in dry-run")
	}

	// --yes removes the file and prunes the ledger.
	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f.opts(func(o *CleanOptions) { o.Out = &out; o.Err = &errw; o.Yes = true }))
	if code != 0 {
		t.Fatalf("clean exit = %d (stderr=%s out=%s)", code, errw.String(), out.String())
	}
	if fileExists(report) {
		t.Fatal("report file still exists after clean")
	}
	if fileExists(f.ledger) {
		t.Fatal("empty ledger should be removed after cleaning everything")
	}
}

func TestCleanKeepsModifiedAndPreExisting(t *testing.T) {
	f := newCleanFixture(t)
	fresh := f.write("work/fresh.json", "fresh")
	modified := f.write("work/modified.json", "v1")
	pre := f.write("work/pre.json", "original")
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: fresh})
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: modified})
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: pre, ExistedBefore: true})
	if err := os.WriteFile(modified, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Force = true
	}))
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (out=%s err=%s)", code, out.String(), errw.String())
	}
	if fileExists(fresh) {
		t.Fatal("fresh file should be removed")
	}
	if fileExists(modified) {
		t.Fatal("modified file should be removed with --force")
	}
	if !fileExists(pre) {
		t.Fatal("pre-existing file must never be removed")
	}
	rep := parseCleanJSON(t, out.String())
	if len(rep.Removed) != 2 {
		t.Fatalf("removed = %+v, want 2", rep.Removed)
	}
	it, ok := findItem(rep.Kept, pre)
	if !ok || !strings.Contains(it.Reason, "pre-existing") {
		t.Fatalf("kept = %+v, want pre-existing reason", rep.Kept)
	}
	l, err := artifacts.Load(f.ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 || l.Entries[0].Path != pre {
		t.Fatalf("ledger entries = %+v, want only pre-existing entry", l.Entries)
	}

	// Without --force a modified file is kept with a hint.
	f2 := newCleanFixture(t)
	mod2 := f2.write("work/mod2.json", "v1")
	f2.record(artifacts.Entry{Type: artifacts.KindReport, Path: mod2})
	if err := os.WriteFile(mod2, []byte("v2!"), 0o644); err != nil {
		t.Fatal(err)
	}
	var o2, e2 strings.Builder
	code = Clean(context.Background(), f2.opts(func(o *CleanOptions) {
		o.Out = &o2
		o.Err = &e2
		o.Yes = true
		o.JSON = true
	}))
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !fileExists(mod2) {
		t.Fatal("modified file removed without --force")
	}
	rep2 := parseCleanJSON(t, o2.String())
	it, ok = findItem(rep2.Kept, mod2)
	if !ok || !strings.Contains(it.Reason, "modified") || !strings.Contains(it.Reason, "--force") {
		t.Fatalf("kept = %+v, want modified reason with --force hint", rep2.Kept)
	}
}

func TestCleanUnsafePathsAndSymlink(t *testing.T) {
	f := newCleanFixture(t)
	target := f.write("work/target.json", "secret")
	link := filepath.Join(f.work, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.work, "adir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, f.work, "/etc/hosts"} {
		if p == "/etc/hosts" {
			if _, err := os.Stat(p); err != nil {
				continue
			}
		}
		f.record(artifacts.Entry{Type: artifacts.KindReport, Path: p, SHA256: "aa"})
	}
	// Raw (unnormalized) entries: a relative path and the ledger itself.
	if err := artifacts.Update(f.ledger, func(l *artifacts.Ledger) error {
		l.Entries = append(l.Entries,
			artifacts.Entry{Type: artifacts.KindReport, Path: "relative.json", SHA256: "aa"},
			artifacts.Entry{Type: artifacts.KindReport, Path: f.ledger, SHA256: "aa"},
		)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Force = true
	}))
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !fileExists(target) || !fileExists(link) || !fileExists(dir) {
		t.Fatal("unsafe targets were touched")
	}
	rep := parseCleanJSON(t, out.String())
	reasons := map[string]string{}
	for _, it := range rep.Kept {
		reasons[filepath.Clean(it.Path)] = it.Reason
	}
	check := func(path, want string) {
		t.Helper()
		it, ok := findItem(rep.Kept, path)
		if !ok {
			t.Fatalf("path %s not kept (kept=%+v)", path, rep.Kept)
		}
		if !strings.Contains(it.Reason, want) {
			t.Fatalf("path %s reason = %q, want %q", path, it.Reason, want)
		}
	}
	check(link, "symlink")
	check(f.work, "not a regular file")
	check("relative.json", "relative")
	if _, err := os.Stat("/etc/hosts"); err == nil {
		check("/etc/hosts", "unsafe path")
	}
	check(f.ledger, "unsafe path")
	if len(rep.Removed) != 0 {
		t.Fatalf("removed = %+v, want none", rep.Removed)
	}
	if fileExists(dir) != true {
		t.Fatal("directory removed")
	}
}

const cleanScenarioYAML = `apiVersion: snc/v1
kind: Scenario
metadata:
  name: example
  version: 1.0.0
  description: test scenario
spec:
  defaultProfile: fast
  profiles:
    fast:
      defaultDuration: 1h
  checks:
    - name: connectivity
      plugin: connectivity
`

const cleanCatalogYAML = `apiVersion: snc/v1
kind: Catalog
scenarios:
  - name: example
    version: 1.0.0
    description: test
    path: scenarios/example/scenario.yaml
`

func writeCleanScenario(t *testing.T, dir string) (sdir string) {
	t.Helper()
	sdir = filepath.Join(dir, "example")
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		t.Fatal(err)
	}
	must := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must("catalog.yaml", cleanCatalogYAML)
	if err := os.WriteFile(filepath.Join(sdir, "scenario.yaml"), []byte(cleanScenarioYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdir, "criteria-default.yaml"), []byte("apiVersion: snc/v1\nkind: Criteria\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdir, "README.md"), []byte("# example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return sdir
}

func oldTime(t *testing.T, paths ...string) {
	t.Helper()
	old := cleanNow.Add(-2 * time.Hour)
	for _, p := range paths {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCleanReportsScan(t *testing.T) {
	f := newCleanFixture(t)
	valid := f.write("work/snc-example-20261225-100000.json", `{"schemaVersion":"1","runId":"20261225-100000-abcd","tool":{"name":"snc"},"scenario":{"name":"example"}}`)
	invalid := f.write("work/snc-other.json", `{"schemaVersion":"1","runId":"x","tool":{"name":"other"},"scenario":{"name":"example"}}`)
	badJSON := f.write("work/snc-broken.json", `not json`)
	validMD := f.write("work/snc-example-20261225-100000.md", "<!-- snc-report schema=1 run=20261225-100000-abcd -->\n# snc Inspection Report\n")
	unrelatedMD := f.write("work/snc-notes.md", "# my notes\n")

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Reports = true
	}))
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (out=%s err=%s)", code, out.String(), errw.String())
	}
	if fileExists(valid) {
		t.Fatal("valid report should be removed")
	}
	if fileExists(validMD) {
		t.Fatal("valid Markdown report should be removed")
	}
	if !fileExists(invalid) || !fileExists(badJSON) || !fileExists(unrelatedMD) {
		t.Fatal("non-snc files must not be removed")
	}
	rep := parseCleanJSON(t, out.String())
	if !hasPath(rep.Removed, valid) || !hasPath(rep.Removed, validMD) || len(rep.Removed) != 2 {
		t.Fatalf("removed = %+v", rep.Removed)
	}
}

func TestCleanScenariosScanAndPrune(t *testing.T) {
	// Custom scenario dir with only pulled files: everything including the
	// directory is pruned when empty.
	f := newCleanFixture(t)
	sdir := writeCleanScenario(t, f.scenario)

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Scenarios = true
	}))
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (out=%s err=%s)", code, out.String(), errw.String())
	}
	rep := parseCleanJSON(t, out.String())
	if len(rep.Removed) != 4 {
		t.Fatalf("removed = %+v, want catalog + 3 scenario files", rep.Removed)
	}
	if fileExists(filepath.Join(f.scenario, "catalog.yaml")) || fileExists(sdir) || fileExists(f.scenario) {
		t.Fatal("pulled scenario files / empty dirs should be removed")
	}

	// Extra user file in the scenario dir keeps the dir (and is not removed).
	f2 := newCleanFixture(t)
	sdir2 := writeCleanScenario(t, f2.scenario)
	if err := os.WriteFile(filepath.Join(sdir2, "user-notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A non-catalog dir must be ignored entirely.
	other := filepath.Join(f2.scenario, "mine")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(other, "scenario.yaml")
	if err := os.WriteFile(otherFile, []byte(cleanScenarioYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f2.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Scenarios = true
	}))
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (out=%s err=%s)", code, out.String(), errw.String())
	}
	if fileExists(sdir2) == false {
		t.Fatal("scenario dir with user file must remain")
	}
	if !fileExists(filepath.Join(sdir2, "user-notes.txt")) {
		t.Fatal("user file removed")
	}
	if !fileExists(otherFile) {
		t.Fatal("unrelated scenario dir must not be touched")
	}
	if fileExists(filepath.Join(f2.scenario, "catalog.yaml")) {
		t.Fatal("catalog.yaml should be removed")
	}
}

func TestCleanTempScan(t *testing.T) {
	oldCheck := processUsesPath
	processUsesPath = func(path string) (bool, bool) { return false, true }
	t.Cleanup(func() { processUsesPath = oldCheck })

	f := newCleanFixture(t)

	// Old report temp file (removed) and a fresh one (kept on disk).
	oldRep := f.write("work/.snc-report-123456", "partial")
	recentRep := f.write("work/.snc-report-recent", "partial")
	oldTime(t, oldRep)

	// Old .pull-* dir in the scenario dir.
	oldPull := filepath.Join(f.scenario, ".pull-example-123")
	if err := os.MkdirAll(oldPull, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldPull, "scenario.yaml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime(t, oldPull)

	// Temp dir: old deps temp file, fresh deps temp file, old run dirs.
	oldDeps := f.write("tmp/snc-deps-stress-ng-123", "body")
	recentDeps := f.write("tmp/snc-deps-stress-ng-456", "body")
	oldTime(t, oldDeps)

	runDir := filepath.Join(f.tmp, "snc-v0.2.0-20261225-100000-abcd")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "snc"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldTime(t, runDir)

	extraDir := filepath.Join(f.tmp, "snc-v0.2.0-20261225-100001-abcd")
	if err := os.MkdirAll(extraDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extraDir, "snc"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extraDir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime(t, extraDir)

	recentDir := filepath.Join(f.tmp, "snc-v0.2.0-20261225-100002-abcd")
	if err := os.MkdirAll(recentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recentDir, "snc"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Temp = true
	}))
	// extraDir is kept ("unexpected contents") so the exit code is 1.
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (out=%s err=%s)", code, out.String(), errw.String())
	}
	for _, p := range []string{oldRep, oldPull, oldDeps, runDir} {
		if fileExists(p) {
			t.Errorf("%s should be removed (clean kept=%+v)", p, parseCleanJSON(t, out.String()).Kept)
		}
	}
	for _, p := range []string{recentRep, recentDeps, recentDir, extraDir} {
		if !fileExists(p) {
			t.Errorf("%s should remain", p)
		}
	}
	rep := parseCleanJSON(t, out.String())
	it, ok := findItem(rep.Kept, extraDir)
	if !ok || it.Reason != "unexpected contents" {
		t.Fatalf("kept = %+v, want extraDir kept for unexpected contents", rep.Kept)
	}
}

func TestCleanTempRunDirGuards(t *testing.T) {
	for _, tc := range []struct {
		name       string
		used, ok   bool
		wantReason string
	}{
		{"in use", true, true, "in use"},
		{"check unavailable", false, false, "in-use check unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldCheck := processUsesPath
			processUsesPath = func(path string) (bool, bool) { return tc.used, tc.ok }
			t.Cleanup(func() { processUsesPath = oldCheck })

			f := newCleanFixture(t)
			runDir := filepath.Join(f.tmp, "snc-v0.2.0-20261225-100000-abcd")
			if err := os.MkdirAll(runDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(runDir, "snc"), []byte("bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			oldTime(t, runDir)

			var out, errw strings.Builder
			code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
				o.Out = &out
				o.Err = &errw
				o.Yes = true
				o.JSON = true
				o.Temp = true
			}))
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (out=%s err=%s)", code, out.String(), errw.String())
			}
			if !fileExists(runDir) {
				t.Fatal("run dir must not be removed")
			}
			rep := parseCleanJSON(t, out.String())
			it, ok := findItem(rep.Kept, runDir)
			if !ok || it.Reason != tc.wantReason {
				t.Fatalf("kept = %+v, want reason %q", rep.Kept, tc.wantReason)
			}
		})
	}
}

func TestCleanToolsLocal(t *testing.T) {
	f := newCleanFixture(t)
	binDir := filepath.Join(f.root, "install", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(binDir, "stress-ng")
	content := []byte("#!/bin/sh\necho ok\n")
	if err := os.WriteFile(tool, content, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	f.record(artifacts.Entry{
		Type: artifacts.KindTool, Path: tool, Root: binDir, Node: "n1",
		Address: "127.0.0.1", Local: true, SHA256: sha,
	})

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Tools = true
	}))
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (out=%s err=%s)", code, out.String(), errw.String())
	}
	if fileExists(tool) {
		t.Fatal("tool should be removed")
	}
	if fileExists(f.ledger) {
		t.Fatal("ledger should be removed")
	}
}

func TestCleanToolsKeepRules(t *testing.T) {
	f := newCleanFixture(t)
	binDir := filepath.Join(f.root, "install", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	modified := filepath.Join(binDir, "iperf3")
	content := []byte("binary")
	if err := os.WriteFile(modified, content, 0o6755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	// Tools recorded with a mismatching checksum.
	f.record(artifacts.Entry{Type: artifacts.KindTool, Path: modified, Root: binDir, Local: true, SHA256: strings.Repeat("0", 64)})
	// Pre-existing tool record.
	pre := filepath.Join(binDir, "fio")
	if err := os.WriteFile(pre, content, 0o755); err != nil {
		t.Fatal(err)
	}
	f.record(artifacts.Entry{Type: artifacts.KindTool, Path: pre, Root: binDir, Local: true, SHA256: sha, ExistedBefore: true})
	// Unsafe install root.
	f.record(artifacts.Entry{Type: artifacts.KindTool, Path: "/usr/bin/stress-ng", Root: "/usr/bin", Local: true, SHA256: sha})
	// Symlink path.
	target := filepath.Join(binDir, "real")
	if err := os.WriteFile(target, content, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(binDir, "snc-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	f.record(artifacts.Entry{Type: artifacts.KindTool, Path: link, Root: binDir, Local: true, SHA256: sha})
	// Remote tool: kept when --remote is not given.
	remote := filepath.Join(binDir, "remote-tool")
	if err := os.WriteFile(remote, content, 0o755); err != nil {
		t.Fatal(err)
	}
	f.record(artifacts.Entry{Type: artifacts.KindTool, Path: remote, Root: binDir, Node: "worker-1", SHA256: sha})

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Tools = true
		o.Force = true
	}))
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	for _, p := range []string{modified, pre, target, link, remote} {
		if !fileExists(p) {
			t.Errorf("%s should remain", p)
		}
	}
	rep := parseCleanJSON(t, out.String())
	reasonOf := func(path string) string {
		it, _ := findItem(rep.Kept, path)
		return it.Reason
	}
	if !strings.Contains(reasonOf(modified), "modified") {
		t.Errorf("modified reason = %q", reasonOf(modified))
	}
	if !strings.Contains(reasonOf(pre), "pre-existing") {
		t.Errorf("pre-existing reason = %q", reasonOf(pre))
	}
	if !strings.Contains(reasonOf(link), "symlink") {
		t.Errorf("symlink reason = %q", reasonOf(link))
	}
	if !strings.Contains(reasonOf(remote), "remote") {
		t.Errorf("remote reason = %q", reasonOf(remote))
	}
	if !strings.Contains(reasonOf("/usr/bin/stress-ng"), "unsafe install dir") {
		t.Errorf("unsafe root reason = %q", reasonOf("/usr/bin/stress-ng"))
	}
	if len(rep.Removed) != 0 {
		t.Fatalf("removed = %+v, want none", rep.Removed)
	}
}

func TestCleanUsageErrors(t *testing.T) {
	f := newCleanFixture(t)
	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Remote = true
	}))
	if code != 2 || !strings.Contains(errw.String(), "--remote requires --config") {
		t.Fatalf("code=%d stderr=%q", code, errw.String())
	}

	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Config = "/tmp/nodes.yaml"
	}))
	if code != 2 || !strings.Contains(errw.String(), "--config is only valid") {
		t.Fatalf("code=%d stderr=%q", code, errw.String())
	}

	// Corrupt ledger is an execution error.
	if err := os.WriteFile(f.ledger, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.DryRun = true
	}))
	if code != 2 {
		t.Fatalf("corrupt ledger exit = %d, want 2", code)
	}
}

func TestCleanJSONOutput(t *testing.T) {
	f := newCleanFixture(t)
	report := f.write("work/snc-example-20261225-100000.json", `{"schemaVersion":"1"}`)
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: report})

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.DryRun = true
		o.JSON = true
	}))
	if code != 0 {
		t.Fatalf("exit = %d, err=%s", code, errw.String())
	}
	rep := parseCleanJSON(t, out.String())
	if rep.SchemaVersion != "1" || !rep.DryRun {
		t.Fatalf("report header = %+v", rep)
	}
	if len(rep.Removed) != 1 || !hasPath(rep.Removed, report) || rep.Summary.Removed != 1 {
		t.Fatalf("removed = %+v summary=%+v", rep.Removed, rep.Summary)
	}
	if !fileExists(report) {
		t.Fatal("dry-run JSON must not delete")
	}
}

func TestCleanMissingFilePrunesLedger(t *testing.T) {
	f := newCleanFixture(t)
	gone := filepath.Join(f.work, "snc-gone.json")
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: gone})
	f.record(artifacts.Entry{Type: artifacts.KindReport, Path: f.write("work/snc-keep.json", "x")})

	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
	}))
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (out=%s err=%s)", code, out.String(), errw.String())
	}
	rep := parseCleanJSON(t, out.String())
	it, ok := findItem(rep.Removed, gone)
	if !ok || !strings.Contains(it.Reason, "already missing") {
		t.Fatalf("removed = %+v, want missing entry", rep.Removed)
	}
	l, err := artifacts.Load(f.ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 0 {
		t.Fatalf("ledger entries = %+v, want empty (both entries removed)", l.Entries)
	}
}

// ---------- remote cleanup (unit tests with a fake executor) ----------

type fakeRemoteExec struct {
	state       string
	inUse       string
	sha         string
	rmFailPlain bool
	sudoOK      bool
	calls       [][]string
}

func (f *fakeRemoteExec) Name() string { return "fake-ssh" }
func (f *fakeRemoteExec) Run(ctx context.Context, argv []string, opts node.RunOptions) (node.Result, error) {
	f.calls = append(f.calls, append([]string(nil), argv...))
	switch argv[0] {
	case "sh":
		script := ""
		if len(argv) > 2 {
			script = argv[2]
		}
		switch {
		case strings.Contains(script, "echo LINK"):
			return node.Result{Stdout: f.state + "\n"}, nil
		case strings.Contains(script, "/proc"):
			return node.Result{Stdout: f.inUse + "\n"}, nil
		}
	case "sha256sum":
		return node.Result{Stdout: f.sha + "  " + argv[1] + "\n"}, nil
	case "true":
		if opts.Sudo && f.sudoOK {
			return node.Result{}, nil
		}
		return node.Result{ExitCode: 1, Stderr: "sudo: a password is required"}, nil
	case "rm":
		if opts.Sudo {
			if f.sudoOK {
				return node.Result{}, nil
			}
			return node.Result{ExitCode: 1, Stderr: "sudo: a password is required"}, nil
		}
		if f.rmFailPlain {
			return node.Result{ExitCode: 1, Stderr: "Permission denied"}, nil
		}
		return node.Result{}, nil
	}
	return node.Result{}, nil
}
func (f *fakeRemoteExec) Start(ctx context.Context, argv []string, opts node.RunOptions, onLine func(string)) (node.Handle, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeRemoteExec) Copy(ctx context.Context, localPath, remotePath string, mode fs.FileMode) error {
	return nil
}
func (f *fakeRemoteExec) Close() error { return nil }

func newRemotePlan(t *testing.T, o *CleanOptions) *cleanPlan {
	t.Helper()
	if o == nil {
		o = &CleanOptions{Now: cleanNow}
	}
	p := &cleanPlan{
		o: o, out: &strings.Builder{}, errw: &strings.Builder{},
		ledgerPath: t.TempDir() + "/artifacts.json",
		seen:       map[string]bool{}, runtimes: map[string]*cleanRuntime{},
	}
	return p
}

func TestPlanRemoteDirRules(t *testing.T) {
	valid := "/tmp/snc-v0.2.0-20261225-100000-abcd"
	runID := "20261225-100000-abcd"
	e := artifacts.Entry{Type: artifacts.KindRemoteDir, Path: valid, Node: "w1", RunID: runID}

	t.Run("remove", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "DIR", inUse: "FREE"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, e)
		if len(p.removes) != 1 || len(p.kept) != 0 {
			t.Fatalf("removes=%d kept=%+v", len(p.removes), p.kept)
		}
		if _, err := p.removes[0].apply(context.Background()); err != nil {
			t.Fatalf("apply: %v", err)
		}
		last := fe.calls[len(fe.calls)-1]
		if len(last) < 3 || last[0] != "rm" || last[1] != "-rf" || last[2] != valid {
			t.Fatalf("last call = %v, want rm -rf %s", last, valid)
		}
	})

	t.Run("unsafe path", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "DIR", inUse: "FREE"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, artifacts.Entry{Type: artifacts.KindRemoteDir, Path: "/etc/passwd", Node: "w1"})
		if len(p.removes) != 0 || len(p.kept) != 1 || p.kept[0].Reason != "unsafe path" {
			t.Fatalf("kept=%+v removes=%d", p.kept, len(p.removes))
		}
		if len(fe.calls) != 0 {
			t.Fatalf("fake exec called for unsafe path: %v", fe.calls)
		}
	})

	t.Run("runid mismatch", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "DIR", inUse: "FREE"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, artifacts.Entry{Type: artifacts.KindRemoteDir, Path: valid, Node: "w1", RunID: "other"})
		if len(p.removes) != 0 || len(p.kept) != 1 || p.kept[0].Reason != "unsafe path" {
			t.Fatalf("kept=%+v removes=%d", p.kept, len(p.removes))
		}
	})

	t.Run("in use", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "DIR", inUse: "INUSE"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, e)
		if len(p.removes) != 0 || len(p.kept) != 1 || p.kept[0].Reason != "in use" {
			t.Fatalf("kept=%+v", p.kept)
		}
	})

	t.Run("symlink", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "LINK", inUse: "FREE"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, e)
		if len(p.removes) != 0 || len(p.kept) != 1 || p.kept[0].Reason != "unsafe (not a directory)" {
			t.Fatalf("kept=%+v", p.kept)
		}
	})

	t.Run("missing", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "MISSING", inUse: "FREE"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, e)
		if len(p.removes) != 0 || len(p.missing) != 1 || len(p.drops) != 1 {
			t.Fatalf("missing=%+v drops=%+v removes=%d", p.missing, p.drops, len(p.removes))
		}
	})

	t.Run("in-use check unsupported", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "DIR", inUse: "UNKNOWN"}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteDir(context.Background(), rt, e)
		if len(p.removes) != 0 || len(p.kept) != 1 || !strings.Contains(p.kept[0].Reason, "in-use check failed") {
			t.Fatalf("kept=%+v", p.kept)
		}
	})
}

func TestPlanRemoteToolRules(t *testing.T) {
	path := "/usr/local/bin/stress-ng"
	root := "/usr/local/bin"
	sha := strings.Repeat("ab", 32)
	e := artifacts.Entry{Type: artifacts.KindTool, Path: path, Root: root, Node: "w1", SHA256: sha}

	t.Run("remove plain", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "FILE", sha: sha, sudoOK: true}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteTool(context.Background(), rt, e)
		if len(p.removes) != 1 {
			t.Fatalf("removes=%d kept=%+v missing=%+v errs=%+v", len(p.removes), p.kept, p.missing, p.errs)
		}
		if _, err := p.removes[0].apply(context.Background()); err != nil {
			t.Fatalf("apply: %v", err)
		}
		// Plain rm succeeded; no sudo check needed.
		for _, c := range fe.calls {
			if c[0] == "true" {
				t.Fatalf("unexpected sudo check call: %v", c)
			}
		}
	})

	t.Run("remove via sudo", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "FILE", sha: sha, rmFailPlain: true, sudoOK: true}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteTool(context.Background(), rt, e)
		if len(p.removes) != 1 {
			t.Fatalf("removes=%d kept=%+v", len(p.removes), p.kept)
		}
		if _, err := p.removes[0].apply(context.Background()); err != nil {
			t.Fatalf("apply: %v", err)
		}
		sawSudoRM := false
		for _, c := range fe.calls {
			if c[0] == "rm" && strings.Contains(strings.Join(c, " "), path) {
				// At least one rm happened; ensure sudo true check happened too.
			}
		}
		for _, c := range fe.calls {
			if c[0] == "true" {
				sawSudoRM = true
			}
		}
		if !sawSudoRM {
			t.Fatalf("expected sudo availability check, calls=%v", fe.calls)
		}
	})

	t.Run("sudo unavailable", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "FILE", sha: sha, rmFailPlain: true, sudoOK: false}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteTool(context.Background(), rt, e)
		if len(p.removes) != 1 {
			t.Fatalf("removes=%d", len(p.removes))
		}
		_, err := p.removes[0].apply(context.Background())
		if err == nil || !strings.Contains(err.Error(), "sudo required on w1") {
			t.Fatalf("apply error = %v, want sudo required", err)
		}
	})

	t.Run("checksum mismatch", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "FILE", sha: strings.Repeat("cd", 32)}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteTool(context.Background(), rt, e)
		if len(p.removes) != 0 || len(p.kept) != 1 || p.kept[0].Reason != "modified (checksum changed)" {
			t.Fatalf("kept=%+v removes=%d", p.kept, len(p.removes))
		}
	})

	t.Run("unsafe path", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "FILE", sha: sha}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		p.planRemoteTool(context.Background(), rt, artifacts.Entry{Type: artifacts.KindTool, Path: "/etc/passwd", Root: "/etc", Node: "w1", SHA256: sha})
		if len(p.removes) != 0 || len(p.kept) != 1 || !strings.Contains(p.kept[0].Reason, "unsafe") {
			t.Fatalf("kept=%+v", p.kept)
		}
	})

	t.Run("pre-existing", func(t *testing.T) {
		fe := &fakeRemoteExec{state: "FILE", sha: sha}
		p := newRemotePlan(t, nil)
		rt := &cleanRuntime{node: node.Node{Name: "w1"}, exec: fe}
		ee := e
		ee.ExistedBefore = true
		p.planRemoteTool(context.Background(), rt, ee)
		if len(p.removes) != 0 || len(p.kept) != 1 || !strings.Contains(p.kept[0].Reason, "pre-existing") {
			t.Fatalf("kept=%+v", p.kept)
		}
	})
}

func TestForbiddenLocalPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	ledger := filepath.Join(home, ".local", "state", "snc", "artifacts.json")
	cases := []struct {
		path string
		want bool
	}{
		{"/etc/hosts", true},
		{"/usr/local/bin/stress-ng", true},
		{"/", true},
		{"/var/lib/foo", true},
		{home, true},
		{filepath.Join(home, ".ssh", "id_rsa"), true},
		{filepath.Join(home, "reports", "snc-example.json"), false},
		{ledger, true},
		{"", true},
		{filepath.Join(os.TempDir(), "x"), false},
	}
	for _, c := range cases {
		if got := forbiddenLocalPath(c.path, ledger); got != c.want {
			t.Errorf("forbiddenLocalPath(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestForbiddenLocalPathRootHome(t *testing.T) {
	t.Setenv("HOME", "/root")
	ledger := "/root/.local/state/snc/artifacts.json"
	cases := []struct {
		path string
		want bool
	}{
		{"/root", true},
		{"/root/.ssh/id_rsa", true},
		{"/root/.gnupg/secring.gpg", true},
		{"/root/.config/snc/scenarios/example/scenario.yaml", false},
		{"/root/.config/snc/scenarios/catalog.yaml", false},
		{"/root/reports/snc-example.json", false},
		{ledger, true},
		{"/etc/hosts", true},
	}
	for _, c := range cases {
		if got := forbiddenLocalPath(c.path, ledger); got != c.want {
			t.Errorf("forbiddenLocalPath(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestValidateToolEntry(t *testing.T) {
	good := artifacts.Entry{Path: "/usr/local/bin/stress-ng", Root: "/usr/local/bin"}
	if _, _, reason := validateToolEntry(good); reason != "" {
		t.Fatalf("good entry rejected: %s", reason)
	}
	bad := []artifacts.Entry{
		{Path: "stress-ng", Root: "/usr/local/bin"},
		{Path: "/usr/bin/stress-ng", Root: "/usr/local/bin"},
		{Path: "/usr/local/bin/.hidden", Root: "/usr/local/bin"},
		{Path: "/etc/stress-ng", Root: "/etc"},
		{Path: "/usr/local/bin/x y", Root: "/usr/local/bin"},
	}
	for _, e := range bad {
		if _, _, reason := validateToolEntry(e); reason == "" {
			t.Errorf("entry %+v accepted, want rejection", e)
		}
	}
	if !toolRootSafe("/usr/local/bin") || !toolRootSafe("/home/u/.local/bin") {
		t.Error("safe roots rejected")
	}
	home, _ := os.UserHomeDir()
	if toolRootSafe("/") || toolRootSafe("/etc") || toolRootSafe("/usr") || toolRootSafe("/usr/bin") || toolRootSafe(filepath.Join(home, ".ssh")) {
		t.Error("unsafe roots accepted")
	}
}

func TestDirContentsOK(t *testing.T) {
	dir := t.TempDir()
	if !dirContentsOK(dir) {
		t.Error("empty dir should be OK")
	}
	if err := os.WriteFile(filepath.Join(dir, "snc"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !dirContentsOK(dir) {
		t.Error("dir with only snc file should be OK")
	}
	if err := os.WriteFile(filepath.Join(dir, "extra"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirContentsOK(dir) {
		t.Error("dir with extra file should not be OK")
	}
}

func TestCleanPlugins(t *testing.T) {
	f := newCleanFixture(t)
	dataDir := filepath.Join(f.root, "data", "snc", "plugins")
	repoRoot := filepath.Join(dataDir, "local")
	writePlugin := func(rel, content string) (string, string) {
		t.Helper()
		p := filepath.Join(repoRoot, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(content))
		return p, hex.EncodeToString(sum[:])
	}
	binA, shaA := writePlugin("cpu/1.0.0/linux/amd64/snc-plugin-cpu-linux-amd64", "cpu amd64")
	f.record(artifacts.Entry{Type: artifacts.KindPlugin, Path: binA, Root: repoRoot, SHA256: shaA})
	binB, shaB := writePlugin("cpu/1.0.0/linux/arm64/snc-plugin-cpu-linux-arm64", "cpu arm64")
	f.record(artifacts.Entry{Type: artifacts.KindPlugin, Path: binB, Root: repoRoot, SHA256: shaB})
	// Modify binB after recording so it is kept without --force.
	if err := os.WriteFile(binB, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	pre, shaP := writePlugin("connectivity/1.0.0/linux/amd64/snc-plugin-connectivity-linux-amd64", "pre")
	f.record(artifacts.Entry{Type: artifacts.KindPlugin, Path: pre, Root: repoRoot, SHA256: shaP, ExistedBefore: true})
	catPath, shaC := writePlugin("catalog.yaml", "catalog")
	f.record(artifacts.Entry{Type: artifacts.KindPlugin, Path: catPath, Root: repoRoot, SHA256: shaC})

	// Explicit reports-only clean must not touch plugins.
	var out, errw strings.Builder
	code := Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Reports = true
	}))
	if code != 0 {
		t.Fatalf("reports-only clean exit = %d (out=%s err=%s)", code, out.String(), errw.String())
	}
	if !fileExists(binA) {
		t.Fatal("reports-only clean removed a plugin binary")
	}

	// Default clean (no category flags) includes plugins.
	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
	}))
	if code != 1 {
		t.Fatalf("default clean exit = %d, want 1 (out=%s err=%s)", code, out.String(), errw.String())
	}
	if fileExists(binA) || fileExists(catPath) {
		t.Errorf("plugin binary/catalog should be removed")
	}
	if !fileExists(binB) || !fileExists(pre) {
		t.Errorf("modified/pre-existing plugins should remain")
	}
	armDir := filepath.Dir(binB)
	if _, err := os.Stat(filepath.Join(repoRoot, "cpu", "1.0.0", "linux", "amd64")); !os.IsNotExist(err) {
		t.Errorf("empty plugin dir should be pruned, err=%v", err)
	}
	rep := parseCleanJSON(t, out.String())
	if it, ok := findItem(rep.Kept, binB); !ok || !strings.Contains(it.Reason, "modified") {
		t.Errorf("binB kept item = %+v ok=%v", it, ok)
	}
	if it, ok := findItem(rep.Kept, pre); !ok || !strings.Contains(it.Reason, "pre-existing") {
		t.Errorf("pre kept item = %+v ok=%v", it, ok)
	}
	if len(rep.Errors) != 0 {
		t.Errorf("errors = %+v", rep.Errors)
	}
	_ = armDir

	// --plugins --force removes the modified plugin but never pre-existing.
	out.Reset()
	errw.Reset()
	code = Clean(context.Background(), f.opts(func(o *CleanOptions) {
		o.Out = &out
		o.Err = &errw
		o.Yes = true
		o.JSON = true
		o.Plugins = true
		o.Force = true
	}))
	if code != 1 {
		t.Fatalf("force clean exit = %d, want 1", code)
	}
	if fileExists(binB) {
		t.Error("modified plugin should be removed with --force")
	}
	if !fileExists(pre) {
		t.Error("pre-existing plugin must never be removed")
	}
}
