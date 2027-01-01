// Package runner orchestrates one snc check run: preflight (SSH auth, sudo,
// binary distribution, dependency probing/installation) followed by the
// scenario's checks, executed serially across checks and concurrently across
// nodes (docs/architecture/architecture.md §6.3).
package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/deps"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/report"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/state"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

// Options configures one run.
type Options struct {
	Scenario        *scenario.Scenario
	Profile         string
	Nodes           []node.Node
	Dials           []node.DialConfig
	Criteria        criteria.Criteria
	BinaryPath      string
	RunID           string
	Store           *state.Store
	StartedAt       time.Time
	Duration        time.Duration             // --duration: overrides every check's duration
	CheckOptions    map[string]map[string]any // --check-param overrides per check
	FailFast        bool
	NodeConcurrency int
	InstallDeps     bool
	DepsSource      string
	InstallDir      string
	// AskSudo prompts for a sudo password for the first node in nodes; when
	// reuseAll is true the same password is tried on every node in nodes.
	AskSudo func(nodes []string) (password string, reuseAll bool, err error)
	// Out receives plain progress lines (non-TUI output); may be nil.
	Out io.Writer
	// Err receives live FAIL/ERROR check lines (stderr in the CLI); may be nil.
	Err io.Writer
	// LedgerPath records generated remote artifacts so `snc clean --remote`
	// can remove leftovers; empty disables recording.
	LedgerPath string
	// Plugins resolves check plugins (defaults to the compiled-in registry).
	Plugins plugin.Provider
}

type nodeRuntime struct {
	idx        int
	node       node.Node
	exec       node.Executor
	dialErr    error
	err        error
	online     bool
	sudoMode   string // root | passwordless | password
	platform   string
	remoteBin  string
	pluginBins map[string]string
	notes      []string
}

type run struct {
	opts    Options
	st      *state.Store
	started time.Time
	sha     string
	rts     []*nodeRuntime
}

// Run executes the scenario and returns the process exit code (0/1/2).
// The final snapshot is left in opts.Store.
func Run(ctx context.Context, opts Options) int {
	r := &run{opts: opts, st: opts.Store, started: opts.StartedAt}
	if r.started.IsZero() {
		r.started = time.Now()
	}
	if opts.BinaryPath == "" {
		if exe, err := os.Executable(); err == nil {
			opts.BinaryPath = exe
			r.opts.BinaryPath = exe
		}
	}
	if data, err := os.ReadFile(r.opts.BinaryPath); err == nil {
		sum := sha256.Sum256(data)
		r.sha = hex.EncodeToString(sum[:])
	}
	r.initState()
	r.log("INFO", "run started · scenario=%s profile=%s nodes=%d", opts.Scenario.Metadata.Name, opts.Profile, len(opts.Nodes))

	// 1. Preflight (SSH auth, sudo, binary distribution, dependencies).
	if !r.preflight(ctx) {
		r.finish(ctx, true)
		r.printFailures("")
		r.cleanup()
		return report.ExitCode(r.st.Snapshot())
	}

	// 2. Scenario checks, serial.
	checks := r.opts.Scenario.EnabledChecks()
	interrupted := false
	for _, c := range checks {
		if c.Name == "connectivity" {
			continue
		}
		if ctx.Err() != nil {
			interrupted = true
			break
		}
		verdict := r.runCheck(ctx, c)
		if verdict == plugin.Fail || verdict == plugin.Error {
			r.printFailures(c.Name)
		}
		if ctx.Err() != nil {
			interrupted = true
			break
		}
		if r.opts.FailFast && (verdict == plugin.Fail || verdict == plugin.Error) {
			r.log("INFO", "fail-fast: stopping after %s verdict %s", c.Name, verdict)
			break
		}
	}
	r.finish(ctx, interrupted)
	r.cleanup()
	return report.ExitCode(r.st.Snapshot())
}

// printFailures writes FAIL/ERROR lines for one check (or every check when
// name is empty) to the terminal error stream.
func (r *run) printFailures(name string) {
	if r.opts.Err == nil {
		return
	}
	for _, ci := range r.st.Snapshot().Checks {
		if name != "" && ci.ID != name {
			continue
		}
		for _, line := range report.FailureLinesForCheck(ci) {
			fmt.Fprintln(r.opts.Err, line)
		}
	}
}

func (r *run) log(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	r.st.AddLog(level, msg)
	if r.opts.Out != nil {
		fmt.Fprintf(r.opts.Out, "[%s] %s\n", strings.ToUpper(level), msg)
	}
}

func checkDisplayName(id string) string {
	switch id {
	case "connectivity":
		return "Node Connectivity"
	case "cpu":
		return "CPU Stress"
	case "memory":
		return "Memory Stress"
	case "iperf2":
		return "Network Throughput"
	case "example":
		return "Example Check"
	}
	return strings.ToUpper(id[:1]) + id[1:]
}

func (r *run) initState() {
	checks := r.opts.Scenario.EnabledChecks()
	hasConn := false
	for _, c := range checks {
		if c.Name == "connectivity" {
			hasConn = true
		}
	}
	r.st.Update(func(s *state.Snapshot) {
		s.Status.State = state.RunRunning
		s.Status.Message = "Preparing run"
		s.Status.StartedAt = r.started.Format(time.RFC3339)
		s.Nodes = make([]state.NodeInfo, 0, len(r.opts.Nodes))
		for _, n := range r.opts.Nodes {
			s.Nodes = append(s.Nodes, state.NodeInfo{
				Name: n.Name, Address: n.Address, Role: string(n.Role),
				State: "unknown", Labels: n.Labels,
			})
		}
		s.Checks = s.Checks[:0]
		if !hasConn {
			s.Checks = append(s.Checks, state.CheckInfo{
				ID: "connectivity", Name: checkDisplayName("connectivity"), Plugin: "connectivity",
				Category: "preflight", State: state.CheckPending,
				Method: "ssh key auth · sudo · snc binary dispatch · sha256 verify",
			})
		}
		for _, c := range checks {
			ci := state.CheckInfo{ID: c.Name, Name: checkDisplayName(c.Name), Plugin: c.Plugin, State: state.CheckPending}
			p, ok := r.provider().Get(c.Plugin)
			if ok {
				d := p.Descriptor()
				ci.Category = d.Category
				if desc, ok := p.(plugin.Describer); ok {
					dur := r.checkDuration(c)
					opts := r.checkOptions(c)
					ci.Method = desc.Describe(opts, dur)
					if dur > 0 {
						ci.DurationSeconds = dur.Seconds()
					}
				}
			}
			s.Checks = append(s.Checks, ci)
		}
		s.Summary.ChecksTotal = len(s.Checks)
	})
}

func (r *run) provider() plugin.Provider { return plugin.ProviderOf(r.opts.Plugins) }

func (r *run) checkDuration(c scenario.CheckSpec) time.Duration {
	if c.Name == "connectivity" {
		return 0
	}
	if r.opts.Duration > 0 {
		return r.opts.Duration
	}
	d, _ := r.opts.Scenario.ResolveDuration(c, r.opts.Profile)
	return d
}

func (r *run) checkOptions(c scenario.CheckSpec) map[string]any {
	out := map[string]any{}
	for k, v := range c.Options {
		out[k] = v
	}
	if ov, ok := r.opts.CheckOptions[c.Name]; ok {
		for k, v := range ov {
			out[k] = v
		}
	}
	return out
}

// ---------- preflight ----------

func (r *run) preflight(ctx context.Context) bool {
	r.st.Update(func(s *state.Snapshot) {
		for i := range s.Checks {
			if s.Checks[i].ID == "connectivity" {
				s.Checks[i].State = state.CheckRunning
				s.Checks[i].StartedAt = time.Now().Format(time.RFC3339)
			}
		}
		s.Status.Message = "Verifying SSH access & dependencies"
	})
	connStart := time.Now()
	r.log("INFO", "preflight started · %d node(s)", len(r.opts.Nodes))

	r.rts = make([]*nodeRuntime, len(r.opts.Nodes))
	for i, n := range r.opts.Nodes {
		rt := &nodeRuntime{idx: i, node: n, remoteBin: binaryRemotePath(r.opts.RunID), pluginBins: map[string]string{}}
		r.rts[i] = rt
	}
	// Dial workers in parallel.
	var wg sync.WaitGroup
	for i := range r.rts {
		rt := r.rts[i]
		if rt.node.Role == node.RoleControl {
			rt.exec = node.NewLocal(rt.node.Name)
			rt.notes = append(rt.notes, "local control node")
			continue
		}
		wg.Add(1)
		go func(rt *nodeRuntime) {
			defer wg.Done()
			cfg := r.opts.Dials[rt.idx]
			e, err := node.DialSSH(ctx, rt.node, cfg)
			if err != nil {
				rt.dialErr = fmt.Errorf("ssh %s@%s:%d: %w", rt.node.User, rt.node.Address, rt.node.Port, err)
				return
			}
			rt.exec = e
			rt.notes = append(rt.notes, "SSH key auth OK")
		}(rt)
	}
	wg.Wait()

	// sudo state for each reachable node.
	for _, rt := range r.rts {
		if rt.dialErr != nil {
			rt.err = rt.dialErr
			continue
		}
		if ri, ok := rt.exec.(node.RemoteInfo); ok && ri.IsRoot() {
			rt.sudoMode = "root"
			rt.notes = append(rt.notes, "root")
			continue
		}
		res, err := rt.exec.Run(ctx, []string{"sudo", "-n", "true"}, node.RunOptions{})
		if err == nil && res.ExitCode == 0 {
			rt.sudoMode = "passwordless"
			rt.notes = append(rt.notes, "sudo OK (passwordless)")
		}
	}
	// Interactive sudo password for nodes that need one (D-26).
	var need []*nodeRuntime
	for _, rt := range r.rts {
		if rt.err == nil && rt.sudoMode == "" {
			need = append(need, rt)
		}
	}
	for len(need) > 0 {
		if r.opts.AskSudo == nil {
			for _, rt := range need {
				rt.err = errors.New("sudo requires a password but no interactive terminal is available; configure NOPASSWD for the SSH user")
			}
			break
		}
		names := make([]string, len(need))
		for i, rt := range need {
			names[i] = rt.node.Name
		}
		pw, reuseAll, err := r.opts.AskSudo(names)
		if err != nil {
			for _, rt := range need {
				rt.err = fmt.Errorf("sudo password: %w", err)
			}
			break
		}
		targets := need
		if !reuseAll {
			targets = need[:1]
		}
		for _, rt := range targets {
			s := sudoState(rt.exec)
			if s == nil {
				rt.err = errors.New("executor does not support sudo")
				continue
			}
			if err := node.TrySudoPassword(ctx, rt.exec, s, pw); err != nil {
				rt.err = fmt.Errorf("sudo authentication failed: %w", err)
				continue
			}
			rt.sudoMode = "password"
			rt.notes = append(rt.notes, "sudo OK (cached password)")
		}
		if reuseAll {
			break
		}
		need = need[1:]
	}

	// Binary distribution + sha256 verification, and platform detection.
	localBin := r.opts.BinaryPath
	for _, rt := range r.rts {
		if rt.err != nil {
			continue
		}
		rt.platform = deps.DetectPlatform(ctx, rt.exec)
		if rt.node.Role == node.RoleControl {
			if r.sha == "" {
				rt.err = fmt.Errorf("cannot read local binary %s", localBin)
				continue
			}
			rt.notes = append(rt.notes, "binary sha256 verified (local "+shortSHA(r.sha)+")")
			continue
		}
		dir := binaryRemoteDir(r.opts.RunID)
		if _, err := rt.exec.Run(ctx, []string{"mkdir", "-p", "-m", "700", dir}, node.RunOptions{}); err != nil {
			rt.err = fmt.Errorf("create remote dir: %w", err)
			continue
		}
		if r.opts.LedgerPath != "" {
			if err := artifacts.Record(r.opts.LedgerPath, artifacts.Entry{
				Type: artifacts.KindRemoteDir, Path: dir,
				Node: rt.node.Name, Address: rt.node.Address, User: rt.node.User, Port: rt.node.Port,
				RunID: r.opts.RunID,
			}); err != nil {
				r.log("WARN", "record artifact %s on %s: %v", dir, rt.node.Name, err)
			}
		}
		if err := rt.exec.Copy(ctx, localBin, rt.remoteBin, 0o755); err != nil {
			rt.err = fmt.Errorf("dispatch snc binary: %w", err)
			continue
		}
		remoteSha, err := remoteSHA256(ctx, rt.exec, rt.remoteBin)
		if err != nil {
			rt.err = fmt.Errorf("verify dispatched binary: %w", err)
			continue
		}
		if r.sha != "" && remoteSha != r.sha {
			rt.err = fmt.Errorf("dispatched binary sha256 mismatch (local %s, remote %s)", shortSHA(r.sha), shortSHA(remoteSha))
			continue
		}
		rt.notes = append(rt.notes, "snc binary dispatched, sha256 verified")
	}

	// Dispatch runtime-loaded plugin binaries to each node according to its
	// platform (plugins from external repositories).
	if err := r.dispatchPlugins(ctx); err != nil {
		r.log("ERROR", "%v", err)
	}

	// Dependency probing / installation for all enabled check plugins.
	tools, toolsErr := r.requirements()
	if toolsErr != nil {
		r.log("ERROR", "resolve dependencies: %v", toolsErr)
		for _, rt := range r.rts {
			if rt.err == nil {
				rt.err = fmt.Errorf("resolve dependencies: %w", toolsErr)
			}
		}
	}
	if len(tools) > 0 {
		for _, rt := range r.rts {
			if rt.err != nil {
				continue
			}
			for _, tool := range tools {
				req := tool.Requirement
				probeTool := deps.WithInstallDir(tool, r.opts.InstallDir)
				pr := deps.Probe(ctx, rt.exec, probeTool, rt.platform)
				if pr.Status == deps.StatusOK {
					rt.notes = append(rt.notes, fmt.Sprintf("%s %s (%s)", req.Name, pr.Found, pr.Status))
					continue
				}
				if r.opts.InstallDeps {
					r.log("INFO", "%s: installing %s (was %s)", rt.node.Name, req.Name, pr.Status)
					act, err := deps.Install(ctx, rt.exec, rt.node.Name, probeTool, deps.InstallOptions{
						Source: r.opts.DepsSource, InstallDir: r.opts.InstallDir, Platform: rt.platform,
						Logf: func(format string, args ...any) { r.log("INFO", format, args...) },
					})
					if err != nil {
						rt.err = fmt.Errorf("dependency %s install failed: %w", req.Name, err)
						break
					}
					pr2 := deps.Probe(ctx, rt.exec, probeTool, rt.platform)
					if pr2.Status != deps.StatusOK {
						rt.err = fmt.Errorf("dependency %s still not satisfied after install (%s)", req.Name, pr2.Status)
						break
					}
					rt.notes = append(rt.notes, fmt.Sprintf("%s %s installed via %s", req.Name, pr2.Found, act.Source))
					if r.opts.LedgerPath != "" && act.Status == "ok" && act.Source == deps.SourceGithub && act.Path != "" && !act.ExistedBefore {
						installDir := r.opts.InstallDir
						if installDir == "" {
							installDir = "/usr/local/bin"
						}
						if sha := tool.SHA256(rt.platform); sha != "" {
							if rerr := artifacts.Record(r.opts.LedgerPath, artifacts.Entry{
								Type: artifacts.KindTool, Path: act.Path, Root: installDir,
								Node: rt.node.Name, Address: rt.node.Address, User: rt.node.User, Port: rt.node.Port,
								Local: rt.node.Role == node.RoleControl, RunID: r.opts.RunID, SHA256: sha,
							}); rerr != nil {
								r.log("WARN", "record artifact %s on %s: %v", act.Path, rt.node.Name, rerr)
							}
						}
					}
					continue
				}
				rt.err = fmt.Errorf("dependency %s %s (found %q, need >= %s on %s): run `snc deps install --scenario %s --config <nodes.yaml> --yes` or pass --install-deps --yes",
					req.Name, pr.Status, pr.Found, req.MinVersion, rt.platform, r.opts.Scenario.Metadata.Name)
				break
			}
		}
	}

	// Aggregate connectivity result.
	failed := false
	verdicts := map[string]string{}
	messages := map[string]string{}
	for _, rt := range r.rts {
		if rt.err != nil {
			failed = true
			verdicts[rt.node.Name] = string(plugin.Fail)
			messages[rt.node.Name] = rt.err.Error()
			r.log("ERROR", "%s: %s", rt.node.Name, rt.err.Error())
			continue
		}
		verdicts[rt.node.Name] = string(plugin.Pass)
		messages[rt.node.Name] = strings.Join(rt.notes, "; ")
		rt.online = true
		r.log("OK", "%s: %s", rt.node.Name, messages[rt.node.Name])
	}

	verdict := string(plugin.Pass)
	if failed {
		verdict = string(plugin.Fail)
	}
	// Mark nodes.
	r.st.Update(func(s *state.Snapshot) {
		for i := range s.Nodes {
			n := &s.Nodes[i]
			if rt := r.rtByName(n.Name); rt != nil {
				if rt.online {
					n.State = "online"
				} else {
					n.State = "offline"
				}
				n.CheckState = state.CheckDone
				n.Verdict = verdicts[n.Name]
				n.Message = messages[n.Name]
				n.Progress = 1
				n.Platform = rt.platform
			} else {
				n.State = "offline"
			}
		}
		for i := range s.Checks {
			c := &s.Checks[i]
			if c.ID != "connectivity" {
				continue
			}
			now := time.Now()
			c.State = state.CheckDone
			c.Verdict = verdict
			c.Progress = 1
			c.FinishedAt = now.Format(time.RFC3339)
			c.DurationSeconds = now.Sub(connStart).Seconds()
			c.NodeVerdicts = verdicts
			c.NodeMessages = messages
			if failed {
				c.Error = "preflight failed"
			}
		}
	})
	r.log("INFO", "preflight finished · verdict=%s", verdict)
	if failed {
		r.log("ERROR", "preflight failed: aborting run before any stress check")
		return false
	}
	return true
}

func (r *run) rtByName(name string) *nodeRuntime {
	for _, rt := range r.rts {
		if rt.node.Name == name {
			return rt
		}
	}
	return nil
}

// dispatchPlugins copies each external-plugin binary required by the
// scenario to every node (platform-specific) and records the per-node path.
func (r *run) dispatchPlugins(ctx context.Context) error {
	names := map[string]plugin.Plugin{}
	for _, c := range r.opts.Scenario.EnabledChecks() {
		if c.Name == "connectivity" {
			continue
		}
		if _, ok := names[c.Plugin]; ok {
			continue
		}
		p, ok := r.provider().Get(c.Plugin)
		if !ok {
			continue
		}
		if _, ok := p.(plugin.BinaryProvider); !ok {
			continue
		}
		names[c.Plugin] = p
	}
	if len(names) == 0 {
		return nil
	}
	for _, rt := range r.rts {
		if rt.err != nil {
			continue
		}
		for name, p := range names {
			bp := p.(plugin.BinaryProvider)
			b, ok := bp.Binary(rt.platform)
			if !ok || b.Path == "" {
				rt.err = fmt.Errorf("plugin %s has no binary for platform %s on node %s", name, rt.platform, rt.node.Name)
				break
			}
			sum, _, err := artifacts.HashFile(b.Path)
			if err != nil {
				rt.err = fmt.Errorf("plugin %s: local binary %s unavailable: %w", name, b.Path, err)
				break
			}
			if b.SHA256 != "" && sum != b.SHA256 {
				rt.err = fmt.Errorf("plugin %s: local binary sha256 mismatch (got %s, want %s)", name, shortSHA(sum), shortSHA(b.SHA256))
				break
			}
			if rt.node.Role == node.RoleControl {
				rt.pluginBins[name] = b.Path
				continue
			}
			dir := binaryRemoteDir(r.opts.RunID) + "/plugins"
			if _, err := rt.exec.Run(ctx, []string{"mkdir", "-p", "-m", "700", dir}, node.RunOptions{}); err != nil {
				rt.err = fmt.Errorf("create remote plugin dir: %w", err)
				break
			}
			remote := dir + "/" + sanitize(name)
			if err := rt.exec.Copy(ctx, b.Path, remote, 0o755); err != nil {
				rt.err = fmt.Errorf("dispatch plugin %s: %w", name, err)
				break
			}
			rsha, err := remoteSHA256(ctx, rt.exec, remote)
			if err != nil {
				rt.err = fmt.Errorf("verify dispatch of plugin %s: %w", name, err)
				break
			}
			if rsha != sum {
				rt.err = fmt.Errorf("plugin %s: dispatched binary sha256 mismatch (local %s, remote %s)", name, shortSHA(sum), shortSHA(rsha))
				break
			}
			rt.pluginBins[name] = remote
			rt.notes = append(rt.notes, fmt.Sprintf("plugin %s dispatched, sha256 verified", name))
		}
		if rt.err != nil {
			continue
		}
	}
	return nil
}

func (r *run) requirements() ([]deps.Tool, error) {
	var descs []plugin.Descriptor
	seen := map[string]bool{}
	for _, c := range r.opts.Scenario.EnabledChecks() {
		if c.Name == "connectivity" || seen[c.Plugin] {
			continue
		}
		p, ok := r.provider().Get(c.Plugin)
		if !ok {
			continue
		}
		seen[c.Plugin] = true
		descs = append(descs, p.Descriptor())
	}
	var resolver deps.ToolResolver
	if res, ok := r.provider().(deps.ToolResolver); ok {
		resolver = res
	}
	return deps.CollectTools(descs, resolver)
}

func sudoState(e node.Executor) *node.Sudo {
	type sudoer interface{ Sudo() *node.Sudo }
	if s, ok := e.(sudoer); ok {
		return s.Sudo()
	}
	return nil
}

func binaryRemoteDir(runID string) string {
	return "/tmp/snc-" + sanitize(version.Version) + "-" + sanitize(runID)
}

func binaryRemotePath(runID string) string {
	return binaryRemoteDir(runID) + "/snc"
}

func sanitize(s string) string {
	if s == "" {
		return "dev"
	}
	var b strings.Builder
	for _, ch := range s {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '.', ch == '_', ch == '-':
			b.WriteRune(ch)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func remoteSHA256(ctx context.Context, exec node.Executor, path string) (string, error) {
	res, err := exec.Run(ctx, []string{"sh", "-c", "sha256sum " + shellQuote(path) + " 2>/dev/null || shasum -a 256 " + shellQuote(path)}, node.RunOptions{})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("sha256 tool failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	fields := strings.Fields(res.Stdout)
	if len(fields) == 0 || len(fields[0]) != 64 {
		return "", fmt.Errorf("unexpected sha256 output %q", strings.TrimSpace(res.Stdout))
	}
	return fields[0], nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ---------- checks ----------

type nodeOutcome struct {
	verdict     plugin.Verdict
	message     string
	errorMsg    string
	metrics     map[string]float64
	labels      map[string]string
	findings    []plugin.Finding
	evidence    string
	consistency []plugin.ConsistencyRule
}

func (r *run) runCheck(ctx context.Context, c scenario.CheckSpec) plugin.Verdict {
	idx := r.findCheck(c.Name)
	start := time.Now()
	dur := r.checkDuration(c)
	optsMap := r.checkOptions(c)

	// Resolve plugin and criteria.
	pInst, ok := r.provider().Get(c.Plugin)
	if !ok {
		r.markCheckError(idx, start, fmt.Errorf("unknown plugin %q", c.Plugin))
		return plugin.Error
	}
	d := pInst.Descriptor()
	checkCriteria := r.criteriaFor(c.Name, d.Name)

	// Pairwise checks (e.g. iperf2) are orchestrated centrally by the runner:
	// start servers on every node, run client tests serially along the plan,
	// stop servers. Non-pairwise plugins keep the per-node collect path.
	if px, ok := pInst.(plugin.PairwiseExecutor); ok {
		plan, err := px.PlanPairwise(r.pairNodes(), optsMap, dur)
		if err == nil {
			return r.runPairCheck(ctx, idx, c, pInst, px, plan, dur, optsMap, checkCriteria, start)
		}
		if !errors.Is(err, plugin.ErrNotPairwise) {
			r.emit("ERROR %s · %s", c.Name, err.Error())
			r.log("ERROR", "%s %s · %s", c.Name, checkDisplayName(c.Name), err.Error())
			r.markCheckError(idx, start, err)
			return plugin.Error
		}
	}

	r.emit("RUN %s · %s · duration=%s · nodes=%d", c.Name, checkDisplayName(c.Name), scenario.FormatDuration(dur), len(r.rts))
	r.log("RUN", "%s started on %d nodes · duration %s", c.Name, len(r.rts), scenario.FormatDuration(dur))
	r.st.Update(func(s *state.Snapshot) {
		ci := &s.Checks[idx]
		ci.State = state.CheckRunning
		ci.StartedAt = start.Format(time.RFC3339)
		ci.DurationSeconds = dur.Seconds()
		ci.Progress = 0
		ci.Verdict = ""
		s.Status.Message = checkDisplayName(c.Name) + " in progress"
		for i := range s.Nodes {
			n := &s.Nodes[i]
			n.CurrentCheck = c.Name
			n.CheckState = state.CheckRunning
			n.Progress = 0
			n.Verdict = ""
			n.Message = "running"
		}
	})

	// Progress ticker: updates elapsed / remaining / progress.
	stop := make(chan struct{})
	tickerDone := make(chan struct{})
	go func() {
		defer close(tickerDone)
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				el := time.Since(start)
				p := 0.0
				if dur > 0 {
					p = el.Seconds() / dur.Seconds()
					if p > 1 {
						p = 1
					}
				}
				r.st.Update(func(s *state.Snapshot) {
					ci := &s.Checks[idx]
					if ci.State != state.CheckRunning {
						return
					}
					ci.ElapsedSeconds = el.Seconds()
					ci.Progress = p
					if rem := dur.Seconds() - el.Seconds(); rem > 0 {
						ci.RemainingSeconds = rem
					}
					s.Status.ElapsedSeconds = time.Since(r.started).Seconds()
					if dur > 0 && dur.Seconds()-el.Seconds() > 0 {
						eta := dur.Seconds() - el.Seconds()
						s.Status.EtaSeconds = &eta
					}
					for i := range s.Nodes {
						if s.Nodes[i].CurrentCheck == c.Name && s.Nodes[i].CheckState == state.CheckRunning {
							s.Nodes[i].Progress = p
						}
					}
				})
			}
		}
	}()

	// Run all nodes concurrently.
	outcomes := make(map[string]*nodeOutcome, len(r.rts))
	var mu sync.Mutex
	sem := make(chan struct{}, max(1, r.opts.NodeConcurrency))
	if r.opts.NodeConcurrency <= 0 {
		sem = make(chan struct{}, len(r.rts))
	}
	var wg sync.WaitGroup
	for _, rt := range r.rts {
		wg.Add(1)
		go func(rt *nodeRuntime) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out := r.collectNode(ctx, rt, c, pInst, optsMap, dur, checkCriteria)
			mu.Lock()
			outcomes[rt.node.Name] = out
			mu.Unlock()
		}(rt)
	}
	wg.Wait()
	close(stop)
	<-tickerDone

	// Aggregate.
	verdicts := make([]plugin.Verdict, 0, len(outcomes))
	nodeVerdicts := map[string]string{}
	nodeMessages := map[string]string{}
	nodeErrors := map[string]string{}
	names := make([]string, 0, len(outcomes))
	for name := range outcomes {
		names = append(names, name)
	}
	sort.Strings(names)

	agg := map[string][]float64{}
	var findings []plugin.Finding
	var evidences []string
	computeErrors := 0
	multi := len(names) > 1
	for _, name := range names {
		o := outcomes[name]
		verdicts = append(verdicts, o.verdict)
		nodeVerdicts[name] = string(o.verdict)
		nodeMessages[name] = o.message
		if o.errorMsg != "" {
			nodeErrors[name] = o.errorMsg
		}
		for k, v := range o.metrics {
			agg[k] = append(agg[k], v)
		}
		computeErrors += int(o.metrics["compute_errors"])
		for _, f := range o.findings {
			if multi {
				cp := f
				cp.Message = "[" + name + "] " + f.Message
				findings = append(findings, cp)
			} else {
				findings = append(findings, f)
			}
		}
		if o.evidence != "" {
			evidences = append(evidences, "["+name+"]\n"+o.evidence)
		}
	}
	// Cross-node consistency rules reported by plugins are evaluated against
	// the metrics collected on every node. Inconsistent nodes are downgraded
	// to WARN (never overriding an existing FAIL/ERROR) and their message is
	// replaced by the consistency finding.
	cr := evaluateConsistency(collectConsistencyRules(outcomes, names), outcomes, names)
	if len(cr.findings) > 0 {
		findings = append(findings, cr.findings...)
		for name, msg := range cr.nodeMessages {
			if plugin.Verdict(nodeVerdicts[name]).Rank() < plugin.Warn.Rank() {
				nodeVerdicts[name] = string(plugin.Warn)
				nodeMessages[name] = msg
			}
		}
	}
	checkVerdict := plugin.Worst(verdicts...)
	for _, f := range cr.findings {
		if f.Verdict.Rank() > checkVerdict.Rank() {
			checkVerdict = f.Verdict
		}
	}
	errMsgs := make([]string, 0, len(nodeErrors))
	for _, name := range names {
		if m, ok := nodeErrors[name]; ok {
			errMsgs = append(errMsgs, name+": "+m)
		}
	}
	errText := strings.Join(errMsgs, "; ")

	metrics := aggregateMetrics(agg)
	finish := time.Now()
	r.st.Update(func(s *state.Snapshot) {
		ci := &s.Checks[idx]
		ci.State = state.CheckDone
		ci.Verdict = string(checkVerdict)
		ci.Progress = 1
		ci.RemainingSeconds = 0
		ci.ElapsedSeconds = finish.Sub(start).Seconds()
		ci.FinishedAt = finish.Format(time.RFC3339)
		ci.NodeVerdicts = nodeVerdicts
		ci.NodeMessages = nodeMessages
		ci.Metrics = metrics
		ci.Findings = toFindingInfo(findings)
		ci.Error = errText
		ci.Evidence = strings.Join(evidences, "\n\n")
		ci.Message = checkMessage(checkVerdict, findings, errText)
		for i := range s.Nodes {
			n := &s.Nodes[i]
			if n.CurrentCheck != c.Name {
				continue
			}
			n.CurrentCheck = ""
			n.CheckState = state.CheckDone
			n.Progress = 1
			n.Verdict = nodeVerdicts[n.Name]
			n.Message = nodeMessages[n.Name]
		}
	})
	r.emit("%s %s · %s", strings.ToUpper(string(checkVerdict)), c.Name, checkDisplayName(c.Name))
	r.log(string(checkLogLevel(checkVerdict)), "%s %s · %s", strings.ToUpper(string(checkVerdict)), c.Name, checkMessage(checkVerdict, findings, errText))
	return checkVerdict
}

func (r *run) collectNode(ctx context.Context, rt *nodeRuntime, c scenario.CheckSpec, p plugin.Plugin, opts map[string]any, dur time.Duration, cc criteria.Criteria) *nodeOutcome {
	out := &nodeOutcome{metrics: map[string]float64{}}
	if rt.err != nil || rt.exec == nil {
		out.verdict = plugin.Error
		out.errorMsg = "node unavailable"
		out.message = "node unavailable: " + rt.errText()
		return out
	}
	r.st.Update(func(s *state.Snapshot) {
		for i := range s.Nodes {
			if s.Nodes[i].Name == rt.node.Name {
				s.Nodes[i].State = "online"
				s.Nodes[i].CurrentCheck = c.Name
				s.Nodes[i].CheckState = state.CheckRunning
				s.Nodes[i].Verdict = ""
			}
		}
	})
	ctxTimeout, cancel := context.WithTimeout(ctx, dur+3*time.Minute)
	defer cancel()

	env := &plugin.Env{
		Node: rt.node, Exec: rt.exec, Profile: plugin.Profile(r.opts.Profile), Duration: dur,
		Options: opts,
		Report: func(metric string, value float64) {
			r.reportLive(c.Name, rt.node.Name, metric, value)
		},
		Logf: func(format string, args ...any) {
			r.log("INFO", "["+rt.node.Name+"] "+format, args...)
		},
		BinaryPath: r.opts.BinaryPath, RunID: r.opts.RunID, IsControl: rt.node.Role == node.RoleControl,
		PluginBinary: rt.pluginBins[c.Plugin],
	}
	data, err := p.Collect(ctxTimeout, env)
	if err != nil {
		out.verdict = plugin.Error
		switch {
		case ctx.Err() != nil:
			out.errorMsg = "interrupted"
			out.message = "interrupted"
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctxTimeout.Err(), context.DeadlineExceeded):
			out.errorMsg = "check timed out"
			out.message = "check timed out"
		default:
			out.errorMsg = err.Error()
			out.message = err.Error()
		}
		return out
	}
	out.metrics = data.Metrics
	out.labels = data.Labels
	out.evidence = data.Evidence
	if out.metrics == nil {
		out.metrics = map[string]float64{}
	}
	findings, err := p.Analyze(ctxTimeout, data, cc)
	if err != nil {
		out.verdict = plugin.Error
		out.errorMsg = "analyze: " + err.Error()
		out.message = out.errorMsg
		return out
	}
	verdict, err := p.Judge(ctxTimeout, findings, cc)
	if err != nil {
		out.verdict = plugin.Error
		out.errorMsg = "judge: " + err.Error()
		out.message = out.errorMsg
		return out
	}
	out.findings = findings
	out.consistency = data.Consistency
	out.verdict = verdict
	out.message = nodeMessage(verdict, findings)
	return out
}

func (r *run) reportLive(check, nodeName, metric string, value float64) {
	idx := r.findCheck(check)
	if idx < 0 {
		return
	}
	r.st.Update(func(s *state.Snapshot) {
		ci := &s.Checks[idx]
		if ci.State != state.CheckRunning {
			return
		}
		var found *state.MetricInfo
		for i := range ci.Metrics {
			if ci.Metrics[i].Key == metric {
				found = &ci.Metrics[i]
				break
			}
		}
		if found != nil {
			found.Value = value
			found.Display = formatMetric(metric, value)
		} else {
			ci.Metrics = append(ci.Metrics, state.MetricInfo{Key: metric, Label: prettyMetric(metric), Value: value, Display: formatMetric(metric, value)})
		}
	})
}

func (r *run) markCheckError(idx int, start time.Time, err error) {
	now := time.Now()
	r.st.Update(func(s *state.Snapshot) {
		ci := &s.Checks[idx]
		ci.State = state.CheckDone
		ci.Verdict = string(plugin.Error)
		ci.Error = err.Error()
		ci.Message = err.Error()
		ci.FinishedAt = now.Format(time.RFC3339)
		ci.DurationSeconds = now.Sub(start).Seconds()
		ci.Progress = 1
		for i := range s.Nodes {
			if s.Nodes[i].CurrentCheck == ci.ID {
				s.Nodes[i].CurrentCheck = ""
				s.Nodes[i].Progress = 1
			}
		}
	})
}

func (r *run) criteriaFor(checkName, pluginName string) criteria.Criteria {
	cc, ok := r.opts.Criteria.Spec.Checks[checkName]
	if !ok && pluginName != checkName {
		cc, ok = r.opts.Criteria.Spec.Checks[pluginName]
	}
	if !ok {
		return r.opts.Criteria
	}
	out := criteria.Criteria{APIVersion: "snc/v1", Kind: "Criteria", Spec: criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{}}}
	if pluginName == checkName {
		out.Spec.Checks[checkName] = cc
		return out
	}
	for id, c := range r.opts.Criteria.Spec.Checks {
		out.Spec.Checks[id] = c
	}
	out.Spec.Checks[pluginName] = cc
	return out
}

func (r *run) findCheck(id string) int {
	snap := r.st.Snapshot()
	for i := range snap.Checks {
		if snap.Checks[i].ID == id {
			return i
		}
	}
	return -1
}

func (r *run) emit(format string, args ...any) {
	if r.opts.Out != nil {
		fmt.Fprintf(r.opts.Out, format+"\n", args...)
	}
}

// ---------- finish / cleanup ----------

func (r *run) finish(ctx context.Context, interrupted bool) {
	finish := time.Now()
	r.st.Update(func(s *state.Snapshot) {
		passed, failed, warn, errored, skipped := 0, 0, 0, 0, 0
		computeErrors := 0
		for i := range s.Checks {
			c := &s.Checks[i]
			switch plugin.Verdict(c.Verdict) {
			case plugin.Pass:
				passed++
			case plugin.Fail:
				failed++
			case plugin.Warn:
				warn++
			case plugin.Error:
				errored++
			case plugin.Skip:
				skipped++
			default:
				if c.State == state.CheckRunning {
					c.State = state.CheckDone
					c.Verdict = string(plugin.Error)
					c.Error = "interrupted"
					c.FinishedAt = finish.Format(time.RFC3339)
					errored++
				}
			}
			for _, f := range c.Findings {
				if f.Metric == "compute_errors" && f.ActualOK {
					computeErrors += int(f.Actual)
				}
			}
		}
		online := 0
		for i := range s.Nodes {
			if s.Nodes[i].State == "online" {
				online++
			}
			if s.Nodes[i].CurrentCheck != "" && (interrupted || s.Status.State == state.RunRunning) {
				s.Nodes[i].CurrentCheck = ""
			}
		}
		stateRun := state.RunPassed
		msg := "All checks passed"
		exitCode := 0
		switch {
		case interrupted || ctx.Err() != nil:
			stateRun = state.RunInterrupted
			msg = "Run interrupted"
			exitCode = 2
		case errored > 0:
			stateRun = state.RunError
			msg = fmt.Sprintf("%d check(s) ended with ERROR", errored)
			exitCode = 2
		case failed > 0:
			stateRun = state.RunFailed
			msg = fmt.Sprintf("%d check(s) ended with FAIL", failed)
			exitCode = 1
		}
		s.Status.State = stateRun
		s.Status.Message = msg
		s.Status.ExitCode = &exitCode
		s.Status.ElapsedSeconds = finish.Sub(r.started).Seconds()
		s.Status.EtaSeconds = nil
		s.Summary.Verdict = report.OverallVerdict(*s)
		s.Summary.Message = msg
		s.Summary.ChecksPassed = passed
		s.Summary.ChecksFailed = failed
		s.Summary.ChecksWarn = warn
		s.Summary.ChecksError = errored
		s.Summary.ChecksSkipped = skipped
		s.Summary.ChecksTotal = len(s.Checks)
		s.Summary.ComputeErrors = computeErrors
		s.Summary.NodesTotal = len(s.Nodes)
		s.Summary.NodesOnline = online
		s.Summary.TotalDurationSeconds = finish.Sub(r.started).Seconds()
	})
	snap := r.st.Snapshot()
	r.log("INFO", "run finished · state=%s verdict=%s exit=%d", snap.Status.State, snap.Summary.Verdict, report.ExitCode(snap))
}

func (r *run) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, rt := range r.rts {
		if rt.exec == nil {
			continue
		}
		if rt.node.Role != node.RoleControl {
			dir := binaryRemoteDir(r.opts.RunID)
			res, rerr := rt.exec.Run(ctx, []string{"rm", "-rf", dir}, node.RunOptions{})
			if r.opts.LedgerPath != "" && rerr == nil && res.ExitCode == 0 {
				_ = artifacts.Remove(r.opts.LedgerPath, func(e artifacts.Entry) bool {
					return e.Type == artifacts.KindRemoteDir && e.Path == dir && e.Node == rt.node.Name
				})
			}
		}
		_ = rt.exec.Close()
	}
}

// ---------- helpers ----------

func (rt *nodeRuntime) errText() string {
	if rt == nil {
		return "unknown"
	}
	if rt.err != nil {
		return rt.err.Error()
	}
	if rt.dialErr != nil {
		return rt.dialErr.Error()
	}
	return "unavailable"
}

func checkMessage(v plugin.Verdict, findings []plugin.Finding, errText string) string {
	if errText != "" {
		return errText
	}
	return nodeMessage(v, findings)
}

func nodeMessage(v plugin.Verdict, findings []plugin.Finding) string {
	for _, f := range findings {
		if f.Verdict == plugin.Fail || f.Verdict == plugin.Error || f.Verdict == plugin.Warn {
			return f.Message
		}
		if f.Verdict == v && v != plugin.Pass {
			return f.Message
		}
	}
	switch v {
	case plugin.Pass:
		return "all rules passed"
	case plugin.Warn:
		return "completed with warnings"
	case plugin.Skip:
		return "skipped"
	}
	return string(v)
}

func checkLogLevel(v plugin.Verdict) string {
	switch v {
	case plugin.Pass:
		return "OK"
	case plugin.Fail:
		return "FAIL"
	case plugin.Error:
		return "ERROR"
	case plugin.Warn:
		return "WARN"
	}
	return "INFO"
}

func aggregateMetrics(agg map[string][]float64) []state.MetricInfo {
	keys := make([]string, 0, len(agg))
	for k := range agg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]state.MetricInfo, 0, len(keys))
	for _, k := range keys {
		vals := agg[k]
		if len(vals) == 0 {
			continue
		}
		var v float64
		switch k {
		case "compute_errors", "oom_events", "workers":
			for _, x := range vals {
				v += x
			}
		case "exit_code":
			v = vals[0]
			for _, x := range vals {
				if int(x) != 0 {
					v = x
				}
			}
		default:
			for _, x := range vals {
				v += x
			}
			v = v / float64(len(vals))
		}
		out = append(out, state.MetricInfo{
			Key: k, Label: prettyMetric(k), Value: v, Display: formatMetric(k, v),
		})
	}
	return out
}

func prettyMetric(k string) string {
	s := strings.ReplaceAll(k, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func formatMetric(k string, v float64) string {
	switch {
	case strings.HasSuffix(k, "percent"):
		return fmt.Sprintf("%.1f%%", v)
	case k == "exit_code", k == "workers", k == "compute_errors", k == "oom_events":
		return fmt.Sprintf("%d", int(v))
	case strings.HasPrefix(k, "pairs_"):
		return fmt.Sprintf("%d", int(v))
	case k == "duration_sec":
		return fmt.Sprintf("%.1fs", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

func toFindingInfo(findings []plugin.Finding) []state.FindingInfo {
	out := make([]state.FindingInfo, 0, len(findings))
	for _, f := range findings {
		out = append(out, state.FindingInfo{
			Metric: f.Metric, Actual: f.Actual, ActualOK: f.ActualOK,
			Expected: f.Expected, Verdict: string(f.Verdict), RuleFrom: f.RuleFrom, Message: f.Message,
		})
	}
	return out
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
