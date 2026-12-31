package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
)

// CleanItem is one removed or kept artifact in the clean output.
type CleanItem struct {
	Type   string `json:"type"`
	Path   string `json:"path"`
	Node   string `json:"node,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// CleanError is one failed cleanup action.
type CleanError struct {
	Type    string `json:"type"`
	Path    string `json:"path"`
	Node    string `json:"node,omitempty"`
	Message string `json:"message"`
}

// CleanSummary counts the clean outcome.
type CleanSummary struct {
	Removed int `json:"removed"`
	Kept    int `json:"kept"`
	Errors  int `json:"errors"`
}

// CleanReport is the JSON output of `snc clean --json`.
type CleanReport struct {
	SchemaVersion string       `json:"schemaVersion"`
	DryRun        bool         `json:"dryRun"`
	Removed       []CleanItem  `json:"removed"`
	Kept          []CleanItem  `json:"kept"`
	Errors        []CleanError `json:"errors"`
	Summary       CleanSummary `json:"summary"`
}

// CleanOptions carries the arguments of `snc clean`.
type CleanOptions struct {
	DryRun      bool
	Yes         bool
	JSON        bool
	Force       bool
	Reports     bool
	Logs        bool
	Scenarios   bool
	Plugins     bool
	Temp        bool
	Tools       bool
	Remote      bool
	Config      string
	ScenarioDir string
	SSH         node.FlagOverrides
	Out         io.Writer
	Err         io.Writer
	IsTTY       bool
	AskSudo     func(nodes []string) (password string, reuseAll bool, err error)

	// Optional overrides (tests keep all state inside a temp dir).
	StatePath string
	WorkDir   string
	TempDir   string
	Now       time.Time
}

func (o *CleanOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

func (o *CleanOptions) errw() io.Writer {
	if o.Err != nil {
		return o.Err
	}
	return os.Stderr
}

func (o *CleanOptions) now() time.Time {
	if !o.Now.IsZero() {
		return o.Now
	}
	return time.Now()
}

func (o *CleanOptions) workDir() string {
	if o.WorkDir != "" {
		return o.WorkDir
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

func (o *CleanOptions) tempDir() string {
	if o.TempDir != "" {
		return o.TempDir
	}
	return os.TempDir()
}

func (o *CleanOptions) scenarioDir() string {
	if o.ScenarioDir != "" {
		return o.ScenarioDir
	}
	return scenario.ConfigDir()
}

type cleanRuntime struct {
	idx       int
	node      node.Node
	dial      node.DialConfig
	exec      node.Executor
	sudoReady bool
}

type planRemove struct {
	item  CleanItem
	key   artifacts.Entry
	drop  bool
	apply func(context.Context) ([]string, error)
	done  bool
}

type cleanPlan struct {
	o          *CleanOptions
	out        io.Writer
	errw       io.Writer
	ledgerPath string
	removes    []*planRemove
	kept       []CleanItem
	errs       []CleanError
	missing    []CleanItem
	drops      []artifacts.Entry
	prune      []string
	seen       map[string]bool
	runtimes   map[string]*cleanRuntime
}

func planKey(kind, path string) string {
	return kind + "\x00" + filepath.Clean(path)
}

func keyOf(e artifacts.Entry) artifacts.Entry {
	return artifacts.Entry{Type: e.Type, Path: e.Path, Node: e.Node}
}

// Clean implements `snc clean`. It removes only artifacts recorded in the
// ledger (plus content-verified legacy artifacts) and never touches system
// packages or SSH trust files.
func Clean(ctx context.Context, o *CleanOptions) int {
	out, errw := o.out(), o.errw()
	fail := func(err error) int {
		fmt.Fprintln(errw, "snc: error:", err)
		return CodeOf(err)
	}
	if o.Remote && o.Config == "" {
		return fail(Usagef("--remote requires --config <nodes.yaml>"))
	}
	if o.Config != "" && !o.Remote {
		return fail(Usagef("--config is only valid together with --remote"))
	}

	all := !o.Reports && !o.Logs && !o.Scenarios && !o.Plugins && !o.Temp && !o.Tools
	wantReports := o.Reports || all
	wantLogs := o.Logs || all
	wantScenarios := o.Scenarios || all
	wantPlugins := o.Plugins || all
	wantTemp := o.Temp || all
	wantTools := o.Tools

	ledgerPath := o.StatePath
	if ledgerPath == "" {
		ledgerPath = artifacts.DefaultPath()
	}
	ledger, err := artifacts.Load(ledgerPath)
	if err != nil {
		return fail(err)
	}

	p := &cleanPlan{
		o: o, out: out, errw: errw, ledgerPath: ledgerPath,
		seen: map[string]bool{}, runtimes: map[string]*cleanRuntime{},
	}
	defer p.close()

	// Paths already tracked in the ledger are never re-processed by the
	// legacy content scans.
	for _, e := range ledger.Entries {
		if e.Path != "" {
			p.seen[planKey(string(e.Type), e.Path)] = true
		}
	}
	p.planLedgerLocal(ledger, wantReports, wantLogs, wantScenarios, wantPlugins)
	if wantTools {
		p.planLocalTools(ledger)
	}
	if wantReports {
		p.scanReports()
	}
	if wantScenarios {
		p.scanScenarios()
	}
	if wantTemp {
		p.scanTemp()
	}
	if o.Remote {
		if err := p.planRemoteEntries(ctx, ledger, wantTools); err != nil {
			return fail(err)
		}
	} else if wantTools {
		p.noteRemoteToolsKept(ledger)
	}

	preview := o.DryRun || !o.Yes
	if !preview {
		for _, r := range p.removes {
			pruned, aerr := r.apply(ctx)
			if aerr != nil {
				p.errs = append(p.errs, CleanError{
					Type: r.item.Type, Path: r.item.Path, Node: r.item.Node, Message: aerr.Error(),
				})
				continue
			}
			r.done = true
			if r.drop {
				p.drops = append(p.drops, r.key)
			}
			p.prune = append(p.prune, pruned...)
		}
		if len(p.drops) > 0 {
			if uerr := artifacts.Remove(ledgerPath, func(e artifacts.Entry) bool {
				for _, k := range p.drops {
					if e.Type == k.Type && e.Path == k.Path && e.Node == k.Node {
						return true
					}
				}
				return false
			}); uerr != nil {
				p.errs = append(p.errs, CleanError{Type: "ledger", Path: ledgerPath, Message: uerr.Error()})
			}
		}
		p.pruneDirs()
	}

	p.writeOutput(preview)
	if !o.Yes && !o.DryRun {
		fmt.Fprintln(errw, "snc: error: refusing to clean without --yes (use --dry-run to preview)")
		return 2
	}
	_, kept, errs := p.finalLists(!preview)
	if len(kept) > 0 || len(errs) > 0 {
		return 1
	}
	return 0
}

func (p *cleanPlan) close() {
	for _, rt := range p.runtimes {
		if rt.exec != nil {
			_ = rt.exec.Close()
		}
	}
}

func (p *cleanPlan) finalLists(executed bool) (removed []CleanItem, kept []CleanItem, errs []CleanError) {
	removed = append(removed, p.missing...)
	for _, r := range p.removes {
		if !executed || r.done {
			removed = append(removed, r.item)
		}
	}
	kept = append(kept, p.kept...)
	errs = append(errs, p.errs...)
	return removed, kept, errs
}

func (p *cleanPlan) writeOutput(dry bool) {
	removed, kept, errs := p.finalLists(!dry)
	rep := CleanReport{
		SchemaVersion: SchemaVersion,
		DryRun:        dry,
		Removed:       nonNilCleanItems(removed),
		Kept:          nonNilCleanItems(kept),
		Errors:        nonNilCleanErrors(errs),
		Summary:       CleanSummary{Removed: len(removed), Kept: len(kept), Errors: len(errs)},
	}
	if p.o.JSON {
		writeJSONOut(p.out, rep)
		return
	}
	header := "snc clean"
	if dry {
		header = "snc clean (dry-run)"
	}
	fmt.Fprintln(p.out, header)
	if len(removed) == 0 && len(kept) == 0 && len(errs) == 0 {
		fmt.Fprintln(p.out, "  nothing to clean")
	}
	for _, it := range removed {
		line := fmt.Sprintf("  remove  %-10s %s", it.Type, displayPath(it))
		if it.Reason != "" {
			line += "  (" + it.Reason + ")"
		}
		fmt.Fprintln(p.out, line)
	}
	if len(kept) > 0 {
		fmt.Fprintln(p.out, "kept:")
		for _, it := range kept {
			fmt.Fprintf(p.out, "  keep    %-10s %s  (%s)\n", it.Type, displayPath(it), it.Reason)
		}
	}
	if len(errs) > 0 {
		fmt.Fprintln(p.out, "errors:")
		for _, e := range errs {
			path := e.Path
			if e.Node != "" {
				path = e.Node + ":" + path
			}
			fmt.Fprintf(p.out, "  error   %-10s %s  %s\n", e.Type, path, e.Message)
		}
	}
	verb := "removed"
	if dry {
		verb = "would remove"
	}
	fmt.Fprintf(p.out, "summary: %d %s · %d kept · %d errors\n", len(removed), verb, len(kept), len(errs))
}

func nonNilCleanItems(in []CleanItem) []CleanItem {
	if in == nil {
		return []CleanItem{}
	}
	return in
}

func nonNilCleanErrors(in []CleanError) []CleanError {
	if in == nil {
		return []CleanError{}
	}
	return in
}

func displayPath(it CleanItem) string {
	if it.Node != "" {
		return it.Node + ":" + it.Path
	}
	return it.Path
}

// ---------- ledger-backed local artifacts ----------

func (p *cleanPlan) planLedgerLocal(ledger *artifacts.Ledger, wantReports, wantLogs, wantScenarios, wantPlugins bool) {
	for i := range ledger.Entries {
		e := ledger.Entries[i]
		var label string
		switch e.Type {
		case artifacts.KindReport:
			if !wantReports {
				continue
			}
			label = "report"
		case artifacts.KindLog:
			if !wantLogs {
				continue
			}
			label = "log"
		case artifacts.KindScenario:
			if !wantScenarios {
				continue
			}
			label = "scenario"
		case artifacts.KindPlugin:
			if !wantPlugins {
				continue
			}
			label = "plugin"
		default:
			continue
		}
		p.planLocalFile(e, label)
	}
}

func (p *cleanPlan) planLocalFile(e artifacts.Entry, label string) {
	item := CleanItem{Type: label, Path: e.Path}
	var prefix []string
	if label == "scenario" {
		prefix = p.scenarioPrune(e)
	} else if label == "plugin" {
		prefix = p.pluginPrune(e)
	}
	resolved, missing, reason := p.checkLocalFile(e.Path, p.ledgerPath)
	if missing {
		p.missing = append(p.missing, CleanItem{Type: label, Path: e.Path, Reason: "already missing"})
		p.drops = append(p.drops, keyOf(e))
		p.prune = append(p.prune, prefix...)
		return
	}
	if reason != "" {
		p.keep(item, reason)
		return
	}
	item.Path = resolved
	if e.ExistedBefore {
		p.keep(item, "pre-existing file (never removed)")
		return
	}
	if e.SHA256 == "" {
		p.keep(item, "no recorded checksum")
		return
	}
	sha, _, err := artifacts.HashFile(resolved)
	if err != nil {
		p.keep(item, "cannot hash: "+err.Error())
		return
	}
	if sha != e.SHA256 && !p.o.Force {
		p.keep(item, "modified since recorded (use --force to remove)")
		return
	}
	p.addRemove(item, keyOf(e), true, func(context.Context) ([]string, error) {
		if err := os.Remove(resolved); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return prefix, nil
	})
}

func (p *cleanPlan) addRemove(item CleanItem, key artifacts.Entry, drop bool, fn func(context.Context) ([]string, error)) {
	p.removes = append(p.removes, &planRemove{item: item, key: key, drop: drop, apply: fn})
}

// checkLocalFile validates a recorded local file path without following
// symlinks in the final component. It returns the resolved path when safe,
// missing=true when the file no longer exists, or a keep reason.
func (p *cleanPlan) checkLocalFile(path, ledgerPath string) (resolved string, missing bool, reason string) {
	if path == "" || !filepath.IsAbs(path) {
		return "", false, "unsafe path (relative)"
	}
	clean := filepath.Clean(path)
	li, err := os.Lstat(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", true, ""
		}
		return "", false, "cannot inspect: " + err.Error()
	}
	if li.Mode()&os.ModeSymlink != 0 {
		return "", false, "symlink (refused)"
	}
	if !li.Mode().IsRegular() {
		return "", false, "not a regular file"
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return "", false, "cannot resolve parent directory: " + err.Error()
	}
	resolved = filepath.Join(parent, filepath.Base(clean))
	if forbiddenLocalPath(resolved, p.ledgerPath) || forbiddenLocalPath(clean, p.ledgerPath) {
		return "", false, "unsafe path"
	}
	return resolved, false, ""
}

func (p *cleanPlan) keep(item CleanItem, reason string) {
	item.Reason = reason
	p.kept = append(p.kept, item)
}

func (p *cleanPlan) scenarioPrune(e artifacts.Entry) []string {
	root := e.Root
	if root == "" {
		root = filepath.Dir(e.Path)
	}
	root = filepath.Clean(root)
	dir := filepath.Clean(filepath.Dir(e.Path))
	var out []string
	if dir != root && strings.HasPrefix(dir, root+string(os.PathSeparator)) {
		out = append(out, dir)
	}
	out = append(out, root)
	if sameDir(root, scenario.ConfigDir()) {
		out = append(out, filepath.Dir(root))
	}
	return out
}

func sameDir(a, b string) bool {
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	return err1 == nil && err2 == nil && filepath.Clean(ca) == filepath.Clean(cb)
}

func (p *cleanPlan) pluginPrune(e artifacts.Entry) []string {
	root := e.Root
	if root == "" {
		return nil
	}
	root = filepath.Clean(root)
	dir := filepath.Clean(filepath.Dir(e.Path))
	var out []string
	for d := dir; d != root && strings.HasPrefix(d, root+string(os.PathSeparator)); d = filepath.Dir(d) {
		out = append(out, d)
	}
	out = append(out, root)
	return out
}

func (p *cleanPlan) pruneDirs() {
	if len(p.prune) == 0 {
		return
	}
	seen := map[string]bool{}
	dirs := make([]string, 0, len(p.prune))
	for _, d := range p.prune {
		d = filepath.Clean(d)
		if d == "" || d == "." || d == "/" || seen[d] {
			continue
		}
		seen[d] = true
		dirs = append(dirs, d)
	}
	// Deepest directories first; os.Remove only succeeds on empty dirs.
	sort.Slice(dirs, func(i, j int) bool {
		return strings.Count(dirs[i], string(os.PathSeparator)) > strings.Count(dirs[j], string(os.PathSeparator))
	})
	for _, d := range dirs {
		if forbiddenLocalPath(d, p.ledgerPath) {
			continue
		}
		_ = os.Remove(d)
	}
}

func forbiddenLocalPath(path, ledgerPath string) bool {
	if path == "" {
		return true
	}
	clean := filepath.Clean(path)
	home, _ := os.UserHomeDir()
	temp := filepath.Clean(os.TempDir())
	tempResolved, _ := filepath.EvalSymlinks(temp)

	under := func(p, root string) bool {
		if root == "" || root == "." {
			return false
		}
		if p == root {
			return true
		}
		return strings.HasPrefix(p, root+string(os.PathSeparator))
	}
	if ledgerPath != "" && under(clean, filepath.Clean(ledgerPath)) {
		return true
	}
	if under(clean, temp) || (tempResolved != "" && under(clean, tempResolved)) {
		return false
	}
	if home != "" && under(clean, filepath.Clean(home)) {
		// The user's own home (including /root when running as root) is an
		// allowed location for reports, logs and pulled scenarios; only the
		// home directory itself and sensitive credential directories are denied.
		if clean == filepath.Clean(home) {
			return true
		}
		for _, sensitive := range []string{".ssh", ".gnupg"} {
			if under(clean, filepath.Join(home, sensitive)) {
				return true
			}
		}
		return false
	}
	deny := []string{
		"/", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/dev",
		"/proc", "/sys", "/var", "/opt", "/root",
		"/private/etc", "/private/var", "/System", "/Library", "/Applications",
	}
	for _, d := range deny {
		if under(clean, filepath.Clean(d)) {
			return true
		}
	}
	return false
}

// ---------- installed tools (local) ----------

func toolRootSafe(root string) bool {
	home, _ := os.UserHomeDir()
	root = filepath.Clean(root)
	if root == "" || root == "." || !filepath.IsAbs(root) {
		return false
	}
	exactDeny := map[string]bool{
		"/": true, "/usr": true, "/etc": true, "/bin": true, "/sbin": true,
		"/lib": true, "/lib64": true, "/boot": true, "/dev": true, "/proc": true,
		"/sys": true, "/var": true, "/opt": true, "/root": true, "/home": true,
	}
	if exactDeny[root] {
		return false
	}
	if home != "" {
		if root == filepath.Clean(home) {
			return false
		}
		if root == filepath.Join(home, ".ssh") || strings.HasPrefix(root, filepath.Join(home, ".ssh")+string(os.PathSeparator)) {
			return false
		}
	}
	for _, d := range []string{
		"/etc", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/dev", "/proc", "/sys", "/root",
		"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib64", "/usr/share", "/usr/include", "/usr/libexec",
	} {
		if root == d || strings.HasPrefix(root, d+string(os.PathSeparator)) {
			return false
		}
	}
	return true
}

var toolBaseRx = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func validateToolEntry(e artifacts.Entry) (path, root, reason string) {
	if e.Path == "" || !filepath.IsAbs(e.Path) {
		return "", "", "unsafe path (relative)"
	}
	path = filepath.Clean(e.Path)
	root = e.Root
	if root == "" {
		root = filepath.Dir(path)
	}
	if !filepath.IsAbs(root) {
		return "", "", "unsafe install dir"
	}
	root = filepath.Clean(root)
	if filepath.Dir(path) != root {
		return "", "", "unsafe path (outside install dir)"
	}
	base := filepath.Base(path)
	if !toolBaseRx.MatchString(base) {
		return "", "", "unsafe path (unexpected file name)"
	}
	if !toolRootSafe(root) {
		return "", "", "unsafe install dir"
	}
	return path, root, ""
}

func (p *cleanPlan) localRuntime(name string) *cleanRuntime {
	if rt, ok := p.runtimes["local"]; ok {
		return rt
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	rt := &cleanRuntime{node: node.Node{Name: name, Role: node.RoleControl}, exec: node.NewLocal(name)}
	p.runtimes["local"] = rt
	return rt
}

func (p *cleanPlan) planLocalTools(ledger *artifacts.Ledger) {
	for i := range ledger.Entries {
		e := ledger.Entries[i]
		if e.Type != artifacts.KindTool {
			continue
		}
		if !(e.Local || e.Node == "") {
			continue // remote tool: needs --remote
		}
		p.planLocalTool(e)
	}
}

func (p *cleanPlan) noteRemoteToolsKept(ledger *artifacts.Ledger) {
	for i := range ledger.Entries {
		e := ledger.Entries[i]
		if e.Type != artifacts.KindTool || (e.Local || e.Node == "") {
			continue
		}
		p.keep(CleanItem{Type: "tool", Path: e.Path, Node: e.Node}, "remote (requires --remote --config)")
	}
}

func (p *cleanPlan) planLocalTool(e artifacts.Entry) {
	item := CleanItem{Type: "tool", Path: e.Path, Node: e.Node}
	path, root, reason := validateToolEntry(e)
	if reason != "" {
		p.keep(item, reason)
		return
	}
	rroot, err := filepath.EvalSymlinks(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			p.missing = append(p.missing, CleanItem{Type: "tool", Path: path, Node: e.Node, Reason: "already missing"})
			p.drops = append(p.drops, keyOf(e))
			return
		}
		p.keep(item, "cannot resolve install dir: "+err.Error())
		return
	}
	li, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			p.missing = append(p.missing, CleanItem{Type: "tool", Path: path, Node: e.Node, Reason: "already missing"})
			p.drops = append(p.drops, keyOf(e))
			return
		}
		p.keep(item, "cannot inspect: "+err.Error())
		return
	}
	if li.Mode()&os.ModeSymlink != 0 {
		p.keep(item, "symlink (refused)")
		return
	}
	if !li.Mode().IsRegular() {
		p.keep(item, "not a regular file")
		return
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		p.keep(item, "cannot resolve parent directory: "+err.Error())
		return
	}
	if parent != rroot {
		p.keep(item, "unsafe path (parent directory changed)")
		return
	}
	if !toolRootSafe(parent) {
		p.keep(item, "unsafe install dir")
		return
	}
	if e.ExistedBefore {
		p.keep(item, "pre-existing tool (never removed)")
		return
	}
	if e.SHA256 == "" {
		p.keep(item, "no recorded checksum")
		return
	}
	sha, _, err := artifacts.HashFile(path)
	if err != nil {
		p.keep(item, "cannot hash: "+err.Error())
		return
	}
	if sha != e.SHA256 {
		p.keep(item, "modified (checksum changed)")
		return
	}
	rt := p.localRuntime(e.Node)
	item.Path = path
	p.addRemove(item, keyOf(e), true, func(ctx context.Context) ([]string, error) {
		return nil, p.removeTool(ctx, rt, path)
	})
}

func (p *cleanPlan) removeTool(ctx context.Context, rt *cleanRuntime, path string) error {
	res, err := rt.exec.Run(ctx, []string{"rm", "-f", path}, node.RunOptions{Timeout: 30 * time.Second})
	if err == nil && res.ExitCode == 0 {
		return nil
	}
	if serr := p.ensureSudo(ctx, rt); serr != nil {
		if err != nil {
			return fmt.Errorf("rm failed: %v; %v", err, serr)
		}
		return fmt.Errorf("rm failed (exit %d): %s; %v", res.ExitCode, strings.TrimSpace(res.Stderr), serr)
	}
	res, err = rt.exec.Run(ctx, []string{"rm", "-f", path}, node.RunOptions{Sudo: true, Timeout: 30 * time.Second})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("rm failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return nil
}

func (p *cleanPlan) ensureSudo(ctx context.Context, rt *cleanRuntime) error {
	if rt.sudoReady {
		return nil
	}
	type sudoExec interface {
		IsRoot() bool
		Sudo() *node.Sudo
	}
	se, ok := rt.exec.(sudoExec)
	name := rt.node.Name
	if name == "" {
		name = "localhost"
	}
	if ok && se.IsRoot() {
		rt.sudoReady = true
		return nil
	}
	res, err := rt.exec.Run(ctx, []string{"true"}, node.RunOptions{Sudo: true, Timeout: 30 * time.Second})
	if err == nil && res.ExitCode == 0 {
		rt.sudoReady = true
		return nil
	}
	ask := p.o.AskSudo
	if ask == nil && p.o.IsTTY {
		ask = func(nodes []string) (string, bool, error) {
			return promptSudo(os.Stdin, p.o.errw(), nodes)
		}
	}
	if ask == nil {
		return fmt.Errorf("sudo required on %s (run as root or configure passwordless sudo)", name)
	}
	pw, _, aerr := ask([]string{name})
	if aerr != nil {
		return aerr
	}
	if pw == "" {
		return fmt.Errorf("sudo password required on %s", name)
	}
	if !ok {
		return fmt.Errorf("sudo required on %s", name)
	}
	if err := node.TrySudoPassword(ctx, rt.exec, se.Sudo(), pw); err != nil {
		return fmt.Errorf("sudo on %s: %w", name, err)
	}
	rt.sudoReady = true
	return nil
}

// ---------- legacy content scans ----------

func (p *cleanPlan) scanReports() {
	work := p.o.workDir()
	if work == "" {
		return
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		return
	}
	for _, de := range entries {
		name := de.Name()
		isJSON := strings.HasSuffix(name, ".json")
		isMarkdown := strings.HasSuffix(name, ".md")
		if !strings.HasPrefix(name, "snc-") || (!isJSON && !isMarkdown) {
			continue
		}
		full := filepath.Join(work, name)
		if p.seen[planKey("report", full)] {
			continue
		}
		li, err := os.Lstat(full)
		if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
			continue
		}
		if forbiddenLocalPath(full, p.ledgerPath) {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if isMarkdown {
			if !isSNCMarkdownReport(data) {
				continue
			}
			p.seen[planKey("report", full)] = true
			p.addRemove(CleanItem{Type: "report", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
				if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
				return []string{full}, nil
			})
			continue
		}
		var hdr struct {
			SchemaVersion string `json:"schemaVersion"`
			RunID         string `json:"runId"`
			Tool          struct {
				Name string `json:"name"`
			} `json:"tool"`
			Scenario struct {
				Name string `json:"name"`
			} `json:"scenario"`
		}
		if json.Unmarshal(data, &hdr) != nil {
			continue
		}
		if hdr.SchemaVersion != "1" || hdr.Tool.Name != "snc" || hdr.RunID == "" || hdr.Scenario.Name == "" {
			continue
		}
		p.seen[planKey("report", full)] = true
		p.addRemove(CleanItem{Type: "report", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
			if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			return nil, nil
		})
	}
}

// isSNCMarkdownReport reports whether data starts with the snc Markdown
// report marker written by report.Markdown and carries a non-empty run id.
func isSNCMarkdownReport(data []byte) bool {
	const prefix = "<!-- snc-report schema=1 run="
	line := data
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		line = data[:i]
	}
	if !bytes.HasPrefix(line, []byte(prefix)) || !bytes.HasSuffix(line, []byte(" -->")) {
		return false
	}
	run := strings.TrimSpace(string(line[len(prefix) : len(line)-len(" -->")]))
	return run != ""
}

var scenarioNameRx = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (p *cleanPlan) scanScenarios() {
	dir := p.o.scenarioDir()
	if dir == "" {
		return
	}
	dir = filepath.Clean(dir)
	catPath := filepath.Join(dir, "catalog.yaml")
	li, err := os.Lstat(catPath)
	if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
		return
	}
	if forbiddenLocalPath(catPath, p.ledgerPath) {
		return
	}
	data, err := os.ReadFile(catPath)
	if err != nil {
		return
	}
	var cat scenario.Catalog
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cat); err != nil {
		return
	}
	if cat.APIVersion != "snc/v1" || cat.Kind != "Catalog" || len(cat.Scenarios) == 0 {
		return
	}
	defaultDir := scenario.ConfigDir()
	addFile := func(full string, prune []string) {
		if p.seen[planKey("scenario", full)] {
			return
		}
		fi, err := os.Lstat(full)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return
		}
		if forbiddenLocalPath(full, p.ledgerPath) {
			return
		}
		p.seen[planKey("scenario", full)] = true
		p.addRemove(CleanItem{Type: "scenario", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
			if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			return prune, nil
		})
	}
	rootPrune := []string{dir}
	if sameDir(dir, defaultDir) {
		rootPrune = append(rootPrune, filepath.Dir(dir))
	}
	for _, e := range cat.Scenarios {
		if !scenarioNameRx.MatchString(e.Name) {
			continue
		}
		sdir := filepath.Join(dir, e.Name)
		spath := filepath.Join(sdir, "scenario.yaml")
		if fi, err := os.Lstat(spath); err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		sc, lerr := scenario.Load(spath)
		if lerr != nil || sc.Metadata.Name != e.Name {
			continue // not the scenario pulled from this catalog
		}
		prune := append([]string{sdir}, rootPrune...)
		for _, f := range []string{"scenario.yaml", "criteria-default.yaml", "README.md", "README.zh-CN.md"} {
			addFile(filepath.Join(sdir, f), prune)
		}
	}
	// catalog.yaml last: it is the index that identifies pulled scenarios.
	addFile(catPath, rootPrune)
}

var runDirNameRx = regexp.MustCompile(`^snc-[0-9A-Za-z._-]+-\d{8}-\d{6}-[0-9a-f]{4}$`)

var runIDRx = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)

func (p *cleanPlan) scanTemp() {
	cutoff := p.o.now().Add(-time.Hour)
	// Leftover report temp files in the working directory.
	if work := p.o.workDir(); work != "" {
		if entries, err := os.ReadDir(work); err == nil {
			for _, de := range entries {
				name := de.Name()
				if !strings.HasPrefix(name, ".snc-report-") {
					continue
				}
				full := filepath.Join(work, name)
				fi, err := os.Lstat(full)
				if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
					continue
				}
				if fi.ModTime().After(cutoff) {
					continue
				}
				if forbiddenLocalPath(full, p.ledgerPath) {
					continue
				}
				p.addRemove(CleanItem{Type: "temp", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
					if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
						return nil, err
					}
					return nil, nil
				})
			}
		}
	}
	// Leftover scenario pull temp dirs.
	if sdir := p.o.scenarioDir(); sdir != "" {
		if entries, err := os.ReadDir(sdir); err == nil {
			for _, de := range entries {
				name := de.Name()
				if !strings.HasPrefix(name, ".pull-") || !de.IsDir() {
					continue
				}
				full := filepath.Join(sdir, name)
				fi, err := os.Lstat(full)
				if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
					continue
				}
				if fi.ModTime().After(cutoff) {
					continue
				}
				if forbiddenLocalPath(full, p.ledgerPath) {
					continue
				}
				p.addRemove(CleanItem{Type: "temp", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
					if err := os.RemoveAll(full); err != nil {
						return nil, err
					}
					return nil, nil
				})
			}
		}
	}
	// Leftover dependency temp files and remote binary staging dirs.
	td := p.o.tempDir()
	entries, err := os.ReadDir(td)
	if err != nil {
		return
	}
	for _, de := range entries {
		name := de.Name()
		full := filepath.Join(td, name)
		fi, err := os.Lstat(full)
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(name, "snc-deps-") && fi.Mode().IsRegular():
			if fi.ModTime().After(cutoff) {
				continue
			}
			if forbiddenLocalPath(full, p.ledgerPath) {
				continue
			}
			full := full
			p.addRemove(CleanItem{Type: "temp", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
				if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
				return nil, nil
			})
		case fi.IsDir() && runDirNameRx.MatchString(name):
			if fi.ModTime().After(cutoff) {
				continue
			}
			if !dirContentsOK(full) {
				p.keep(CleanItem{Type: "temp", Path: full}, "unexpected contents")
				continue
			}
			used, ok := processUsesPath(full)
			if !ok {
				p.keep(CleanItem{Type: "temp", Path: full}, "in-use check unavailable")
				continue
			}
			if used {
				p.keep(CleanItem{Type: "temp", Path: full}, "in use")
				continue
			}
			if forbiddenLocalPath(full, p.ledgerPath) {
				continue
			}
			full := full
			p.addRemove(CleanItem{Type: "temp", Path: full}, artifacts.Entry{}, false, func(context.Context) ([]string, error) {
				if err := os.RemoveAll(full); err != nil {
					return nil, err
				}
				return nil, nil
			})
		}
	}
}

func dirContentsOK(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	if len(entries) == 0 {
		return true
	}
	if len(entries) > 1 {
		return false
	}
	if entries[0].Name() != "snc" {
		return false
	}
	fi, err := os.Lstat(filepath.Join(dir, "snc"))
	return err == nil && fi.Mode().IsRegular()
}

// processUsesPath is a package variable so tests can stub the process table
// query (the macOS sandbox denies running ps).
var processUsesPath = defaultProcessUsesPath

func defaultProcessUsesPath(path string) (used bool, ok bool) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		cmd = exec.Command("ps", "-eo", "args=")
	case "darwin":
		cmd = exec.Command("ps", "-axo", "command=")
	default:
		return false, false
	}
	out, err := cmd.Output()
	if err != nil {
		return false, false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, path) {
			return true, true
		}
	}
	return false, true
}

// ---------- remote cleanup ----------

func (p *cleanPlan) planRemoteEntries(ctx context.Context, ledger *artifacts.Ledger, wantTools bool) error {
	var entries []artifacts.Entry
	for i := range ledger.Entries {
		e := ledger.Entries[i]
		switch {
		case e.Type == artifacts.KindRemoteDir:
			entries = append(entries, e)
		case e.Type == artifacts.KindTool && wantTools && !(e.Local || e.Node == ""):
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	nodes, dials, err := LoadNodes(p.o.Config, p.o.SSH)
	if err != nil {
		return err
	}
	byName := map[string]int{}
	byAddr := map[string]int{}
	for i, n := range nodes {
		if _, dup := byName[n.Name]; !dup {
			byName[n.Name] = i
		}
		if n.Address != "" {
			if _, dup := byAddr[n.Address]; !dup {
				byAddr[n.Address] = i
			}
		}
	}
	type matched struct {
		e   artifacts.Entry
		idx int
	}
	var todo []matched
	for _, e := range entries {
		idx := -1
		if e.Node != "" {
			if i, ok := byName[e.Node]; ok {
				idx = i
			}
		}
		if idx < 0 && e.Address != "" {
			if i, ok := byAddr[e.Address]; ok {
				idx = i
			}
		}
		if idx < 0 {
			p.keep(CleanItem{Type: string(e.Type), Path: e.Path, Node: e.Node}, "node not found in --config")
			continue
		}
		todo = append(todo, matched{e: e, idx: idx})
	}
	// Connect to every involved node before planning any deletion.
	for _, m := range todo {
		n := nodes[m.idx]
		if _, ok := p.runtimes[n.Name]; ok {
			continue
		}
		rt := &cleanRuntime{idx: m.idx, node: n, dial: dials[m.idx]}
		if dials[m.idx].Host == "" {
			rt.exec = node.NewLocal(n.Name)
		} else {
			ex, derr := node.DialSSH(ctx, n, dials[m.idx])
			if derr != nil {
				return fmt.Errorf("connect %s: %w", n.Name, derr)
			}
			rt.exec = ex
		}
		p.runtimes[n.Name] = rt
	}
	for _, m := range todo {
		rt := p.runtimes[nodes[m.idx].Name]
		switch m.e.Type {
		case artifacts.KindRemoteDir:
			p.planRemoteDir(ctx, rt, m.e)
		case artifacts.KindTool:
			p.planRemoteTool(ctx, rt, m.e)
		}
	}
	return nil
}

var remoteDirRx = regexp.MustCompile(`^/tmp/snc-[0-9A-Za-z._-]+-\d{8}-\d{6}-[0-9a-f]{4}$`)

func (p *cleanPlan) planRemoteDir(ctx context.Context, rt *cleanRuntime, e artifacts.Entry) {
	item := CleanItem{Type: "remote-dir", Path: e.Path, Node: rt.node.Name}
	if !remoteDirRx.MatchString(e.Path) {
		p.keep(item, "unsafe path")
		return
	}
	if e.RunID != "" {
		if !runIDRx.MatchString(e.RunID) || !strings.HasSuffix(e.Path, "-"+e.RunID) {
			p.keep(item, "unsafe path")
			return
		}
	}
	state, err := p.remotePathState(ctx, rt, e.Path)
	if err != nil {
		p.keep(item, "cannot inspect: "+err.Error())
		return
	}
	if state == "missing" {
		p.missing = append(p.missing, CleanItem{Type: "remote-dir", Path: e.Path, Node: rt.node.Name, Reason: "already missing"})
		p.drops = append(p.drops, keyOf(e))
		return
	}
	if state != "dir" {
		p.keep(item, "unsafe (not a directory)")
		return
	}
	inUse, err := p.remoteDirInUse(ctx, rt, e.Path)
	if err != nil {
		p.keep(item, "in-use check failed: "+err.Error())
		return
	}
	if inUse {
		p.keep(item, "in use")
		return
	}
	path := e.Path
	p.addRemove(item, keyOf(e), true, func(ctx context.Context) ([]string, error) {
		res, err := rt.exec.Run(ctx, []string{"rm", "-rf", path}, node.RunOptions{Timeout: 60 * time.Second})
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, fmt.Errorf("rm -rf failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr))
		}
		return nil, nil
	})
}

func (p *cleanPlan) planRemoteTool(ctx context.Context, rt *cleanRuntime, e artifacts.Entry) {
	item := CleanItem{Type: "tool", Path: e.Path, Node: rt.node.Name}
	path, _, reason := validateToolEntry(e)
	if reason != "" {
		p.keep(item, reason)
		return
	}
	item.Path = path
	if e.ExistedBefore {
		p.keep(item, "pre-existing tool (never removed)")
		return
	}
	if e.SHA256 == "" {
		p.keep(item, "no recorded checksum")
		return
	}
	state, err := p.remotePathState(ctx, rt, path)
	if err != nil {
		p.keep(item, "cannot inspect: "+err.Error())
		return
	}
	if state == "missing" {
		p.missing = append(p.missing, CleanItem{Type: "tool", Path: path, Node: rt.node.Name, Reason: "already missing"})
		p.drops = append(p.drops, keyOf(e))
		return
	}
	if state != "file" {
		p.keep(item, "unsafe (not a regular file)")
		return
	}
	sha, err := p.remoteSHA256(ctx, rt, path)
	if err != nil {
		p.keep(item, "cannot verify checksum: "+err.Error())
		return
	}
	if sha != e.SHA256 {
		p.keep(item, "modified (checksum changed)")
		return
	}
	p.addRemove(item, keyOf(e), true, func(ctx context.Context) ([]string, error) {
		return nil, p.removeTool(ctx, rt, path)
	})
}

func (p *cleanPlan) remotePathState(ctx context.Context, rt *cleanRuntime, path string) (string, error) {
	script := `if [ -L "$1" ]; then echo LINK; elif [ -f "$1" ]; then echo FILE; elif [ -d "$1" ]; then echo DIR; elif [ -e "$1" ]; then echo OTHER; else echo MISSING; fi`
	res, err := rt.exec.Run(ctx, []string{"sh", "-c", script, "sh", path}, node.RunOptions{Timeout: 30 * time.Second})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("inspect failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	switch strings.TrimSpace(res.Stdout) {
	case "LINK":
		return "link", nil
	case "FILE":
		return "file", nil
	case "DIR":
		return "dir", nil
	case "OTHER":
		return "other", nil
	case "MISSING":
		return "missing", nil
	}
	return "", fmt.Errorf("unexpected inspect output %q", strings.TrimSpace(res.Stdout))
}

func (p *cleanPlan) remoteDirInUse(ctx context.Context, rt *cleanRuntime, path string) (bool, error) {
	// The path is passed as an argument, so this shell and its ancestors
	// (the SSH command wrapper) have the path in their own cmdline: skip the
	// whole PPID chain before scanning other processes.
	script := `if [ ! -d /proc ]; then echo UNKNOWN; exit 0; fi
skip=""
p=$$
while [ -n "$p" ] && [ "$p" -gt 1 ]; do
  skip="$skip $p"
  p=$(awk '{sub(/^.*\) /, ""); print $2}' "/proc/$p/stat" 2>/dev/null)
  [ -n "$p" ] || break
done
for c in /proc/[0-9]*/cmdline; do
  pid=${c#/proc/}; pid=${pid%/cmdline}
  case " $skip " in *" $pid "*) continue;; esac
  [ -r "$c" ] || continue
  if tr '\0' ' ' < "$c" 2>/dev/null | grep -F -q -e "$1"; then echo INUSE; exit 0; fi
done
echo FREE`
	res, err := rt.exec.Run(ctx, []string{"sh", "-c", script, "sh", path}, node.RunOptions{Timeout: 30 * time.Second})
	if err != nil {
		return false, err
	}
	if res.ExitCode != 0 {
		return false, fmt.Errorf("in-use check failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	switch strings.TrimSpace(res.Stdout) {
	case "INUSE":
		return true, nil
	case "FREE":
		return false, nil
	default:
		return false, errors.New("remote has no /proc; cannot verify the directory is unused")
	}
}

func (p *cleanPlan) remoteSHA256(ctx context.Context, rt *cleanRuntime, path string) (string, error) {
	parse := func(out string) string {
		for _, f := range strings.Fields(out) {
			if len(f) == 64 && isHex(f) {
				return strings.ToLower(f)
			}
		}
		return ""
	}
	res, err := rt.exec.Run(ctx, []string{"sha256sum", path}, node.RunOptions{Timeout: 60 * time.Second})
	if err == nil && res.ExitCode == 0 {
		if sha := parse(res.Stdout); sha != "" {
			return sha, nil
		}
	}
	res2, err2 := rt.exec.Run(ctx, []string{"shasum", "-a", "256", path}, node.RunOptions{Timeout: 60 * time.Second})
	if err2 == nil && res2.ExitCode == 0 {
		if sha := parse(res2.Stdout); sha != "" {
			return sha, nil
		}
	}
	if err != nil {
		return "", err
	}
	if err2 != nil {
		return "", err2
	}
	return "", fmt.Errorf("sha256sum/shasum failed (exit %d/%d)", res.ExitCode, res2.ExitCode)
}

func isHex(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return s != ""
}
