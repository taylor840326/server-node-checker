package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/deps"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
)

// DepsOptions carries the arguments shared by `snc deps check|install`.
type DepsOptions struct {
	ScenarioArg string
	ScenarioDir string
	Config      string
	SSH         node.FlagOverrides
	JSON        bool
	Yes         bool
	DryRun      bool
	Force       bool
	DepsSource  string
	InstallDir  string
	Out         io.Writer
	Err         io.Writer
	Plugins     plugin.Provider
}

func (o *DepsOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

func (o *DepsOptions) errw() io.Writer {
	if o.Err != nil {
		return o.Err
	}
	return os.Stderr
}

// scenarioPlugins returns the deduplicated plugin names and descriptors of the
// enabled checks, skipping the framework connectivity preflight. Unknown
// plugins are usage errors (D-14).
func scenarioPlugins(p plugin.Provider, sc *scenario.Scenario) ([]string, []plugin.Descriptor, error) {
	p = plugin.ProviderOf(p)
	var names []string
	var descs []plugin.Descriptor
	seen := map[string]bool{}
	for _, c := range sc.EnabledChecks() {
		if c.Plugin == "connectivity" {
			continue
		}
		if seen[c.Plugin] {
			continue
		}
		pl, ok := p.Get(c.Plugin)
		if !ok {
			return nil, nil, Usagef("scenario %q references unknown plugin %q; run `snc plugins update --yes` to download plugins, or `snc plugins list` to see installed plugins", sc.Metadata.Name, c.Plugin)
		}
		seen[c.Plugin] = true
		names = append(names, c.Plugin)
		descs = append(descs, pl.Descriptor())
	}
	return names, descs, nil
}

// connectNode opens the executor for node i: the local control node uses the
// local executor, every other node dials SSH.
func connectNode(ctx context.Context, i int, nodes []node.Node, dials []node.DialConfig) (node.Executor, bool, error) {
	if i >= len(dials) || dials[i].Host == "" {
		return node.NewLocal(nodes[i].Name), true, nil
	}
	exec, err := node.DialSSH(ctx, nodes[i], dials[i])
	if err != nil {
		return nil, false, err
	}
	return exec, true, nil
}

// DepReqJSON is one dependency in the deps JSON output.
type DepReqJSON struct {
	Name       string `json:"name"`
	MinVersion string `json:"minVersion"`
}

// DepsJSON is the machine-readable output of deps check / install.
type DepsJSON struct {
	SchemaVersion string               `json:"schemaVersion"`
	Scenario      string               `json:"scenario"`
	Plugins       []string             `json:"plugins"`
	Dependencies  []DepReqJSON         `json:"dependencies"`
	Nodes         []DepsNodeJSON       `json:"nodes"`
	Summary       DepsSummaryJSON      `json:"summary"`
	Actions       []deps.InstallAction `json:"actions,omitempty"`
}

// DepsSummaryJSON counts tool states across nodes.
type DepsSummaryJSON struct {
	OK       int `json:"ok"`
	Missing  int `json:"missing"`
	Outdated int `json:"outdated"`
	Errors   int `json:"errors"`
}

func toolResolver(p plugin.Provider) deps.ToolResolver {
	if r, ok := plugin.ProviderOf(p).(deps.ToolResolver); ok {
		return r
	}
	return nil
}

// depReqs converts resolved tools for JSON.
func depReqs(tools []deps.Tool) []DepReqJSON {
	out := make([]DepReqJSON, 0, len(tools))
	for _, t := range tools {
		out = append(out, DepReqJSON{Name: t.Name, MinVersion: t.Requirement.MinVersion})
	}
	return out
}

func countTool(sum *DepsSummaryJSON, status string) {
	switch status {
	case deps.StatusOK:
		sum.OK++
	case deps.StatusMissing:
		sum.Missing++
	case deps.StatusOld:
		sum.Outdated++
	default:
		sum.Errors++
	}
}

func printToolTable(w io.Writer, nodes []DepsNodeJSON) {
	fmt.Fprintf(w, "%-18s %-14s %-10s %-10s %s\n", "NODE", "TOOL", "REQUIRED", "FOUND", "STATUS")
	for _, n := range nodes {
		if !n.Reachable {
			fmt.Fprintf(w, "%-18s %-14s %-10s %-10s %s\n", n.Name, "-", "-", "-", "UNREACHABLE")
			continue
		}
		if len(n.Tools) == 0 {
			fmt.Fprintf(w, "%-18s %-14s %-10s %-10s %s\n", n.Name, "-", "-", "-", "OK")
			continue
		}
		for _, t := range n.Tools {
			fmt.Fprintf(w, "%-18s %-14s %-10s %-10s %s\n", n.Name, t.Name, t.Required, nonEmptyDash(t.Found), strings.ToUpper(t.Status))
		}
	}
}

func nonEmptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// DepsNodeJSON is one node's dependency probe result.
type DepsNodeJSON struct {
	Name      string         `json:"name"`
	Address   string         `json:"address"`
	Reachable bool           `json:"reachable"`
	Tools     []DepsToolJSON `json:"tools"`
	Error     string         `json:"error,omitempty"`
}

// DepsToolJSON is one tool probe result.
type DepsToolJSON struct {
	Name     string `json:"name"`
	Required string `json:"required"`
	Found    string `json:"found,omitempty"`
	Status   string `json:"status"`
	Path     string `json:"path,omitempty"`
}

func probeNodes(ctx context.Context, nodes []node.Node, dials []node.DialConfig, tools []deps.Tool) ([]DepsNodeJSON, int, error) {
	out := make([]DepsNodeJSON, 0, len(nodes))
	sshFailures := 0
	for i, n := range nodes {
		dn := DepsNodeJSON{Name: n.Name, Address: n.Address, Tools: []DepsToolJSON{}}
		exec, reachable, err := connectNode(ctx, i, nodes, dials)
		if err != nil {
			dn.Reachable = false
			dn.Error = err.Error()
			out = append(out, dn)
			sshFailures++
			continue
		}
		dn.Reachable = reachable
		platform := deps.DetectPlatform(ctx, exec)
		for _, tool := range tools {
			res := deps.Probe(ctx, exec, tool, platform)
			dn.Tools = append(dn.Tools, DepsToolJSON{
				Name: tool.Name, Required: res.Required, Found: res.Found, Status: res.Status, Path: res.Path,
			})
		}
		_ = exec.Close()
		out = append(out, dn)
	}
	return out, sshFailures, nil
}

// DepsCheck implements `snc deps check` (read-only). Exit codes: 0 all
// satisfied, 1 missing/old/unsupported, 2 SSH or probe error (D-28).
func DepsCheck(ctx context.Context, o *DepsOptions) int {
	out, errw := o.out(), o.errw()
	fail := func(err error) int {
		fmt.Fprintln(errw, "snc: error:", err)
		return CodeOf(err)
	}
	sc, err := LoadScenario(o.ScenarioArg, o.ScenarioDir)
	if err != nil {
		return fail(err)
	}
	pluginNames, descs, err := scenarioPlugins(o.Plugins, sc)
	if err != nil {
		return fail(err)
	}
	nodes, dials, err := LoadNodes(o.Config, o.SSH)
	if err != nil {
		return fail(err)
	}
	tools, err := deps.CollectTools(descs, toolResolver(o.Plugins))
	if err != nil {
		return fail(Usagef("%v", err))
	}

	dnodes, sshFailures, _ := probeNodes(ctx, nodes, dials, tools)
	summary := DepsSummaryJSON{}
	for _, n := range dnodes {
		for _, t := range n.Tools {
			countTool(&summary, t.Status)
		}
	}

	rep := DepsJSON{
		SchemaVersion: SchemaVersion,
		Scenario:      sc.Metadata.Name,
		Plugins:       nonNil(pluginNames),
		Dependencies:  depReqs(tools),
		Nodes:         dnodes,
		Summary:       summary,
	}
	if o.JSON {
		writeJSONOut(out, rep)
	} else {
		fmt.Fprintf(out, "scenario %s · plugins: %s\n", sc.Metadata.Name, strings.Join(pluginNames, ", "))
		for _, t := range tools {
			fmt.Fprintf(out, "dependency %s >= %s\n", t.Name, t.Requirement.MinVersion)
		}
		printToolTable(out, dnodes)
		for _, n := range dnodes {
			if !n.Reachable && n.Error != "" {
				fmt.Fprintf(errw, "snc: node %s: %s\n", n.Name, n.Error)
			}
		}
		fmt.Fprintf(out, "summary: %d ok · %d missing · %d outdated · %d errors\n",
			summary.OK, summary.Missing, summary.Outdated, summary.Errors)
	}

	if sshFailures > 0 || summary.Errors > 0 {
		return 2
	}
	if summary.Missing > 0 || summary.Outdated > 0 {
		return 1
	}
	return 0
}

// DepsInstall implements `snc deps install`. Without --dry-run it requires
// --yes (D-28). Exit codes: 0 all satisfied after install, 1 partial failure,
// 2 usage / SSH error.
func DepsInstall(ctx context.Context, o *DepsOptions) int {
	out, errw := o.out(), o.errw()
	fail := func(err error) int {
		fmt.Fprintln(errw, "snc: error:", err)
		return CodeOf(err)
	}
	sc, err := LoadScenario(o.ScenarioArg, o.ScenarioDir)
	if err != nil {
		return fail(err)
	}
	if !o.DryRun && !o.Yes {
		return fail(Usagef("refusing to install dependencies without --yes (use --dry-run to preview)"))
	}
	pluginNames, descs, err := scenarioPlugins(o.Plugins, sc)
	if err != nil {
		return fail(err)
	}
	nodes, dials, err := LoadNodes(o.Config, o.SSH)
	if err != nil {
		return fail(err)
	}
	tools, err := deps.CollectTools(descs, toolResolver(o.Plugins))
	if err != nil {
		return fail(Usagef("%v", err))
	}
	if len(tools) == 0 {
		if o.JSON {
			writeJSONOut(out, DepsJSON{SchemaVersion: SchemaVersion, Scenario: sc.Metadata.Name, Plugins: nonNil(pluginNames), Dependencies: []DepReqJSON{}, Nodes: []DepsNodeJSON{}, Summary: DepsSummaryJSON{}})
		} else {
			fmt.Fprintf(out, "scenario %s has no external dependencies\n", sc.Metadata.Name)
		}
		return 0
	}
	installDir := o.InstallDir
	if installDir == "" {
		installDir = "/usr/local/bin"
	}
	source := o.DepsSource
	if source == "" {
		source = deps.SourceAuto
	}

	var actions []deps.InstallAction
	dnodes := make([]DepsNodeJSON, 0, len(nodes))
	sshFailures := 0
	installFailed := false
	var firstErr error
	for i, n := range nodes {
		dn := DepsNodeJSON{Name: n.Name, Address: n.Address, Tools: []DepsToolJSON{}}
		exec, reachable, err := connectNode(ctx, i, nodes, dials)
		if err != nil {
			dn.Reachable = false
			dn.Error = err.Error()
			dnodes = append(dnodes, dn)
			sshFailures++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		dn.Reachable = reachable
		isLocal := i >= len(dials) || dials[i].Host == ""
		platform := deps.DetectPlatform(ctx, exec)
		logf := func(format string, args ...any) {
			fmt.Fprintf(errw, "deps: "+format+"\n", args...)
		}
		for _, tool := range tools {
			probeTool := deps.WithInstallDir(tool, installDir)
			act, ierr := deps.Install(ctx, exec, n.Name, probeTool, deps.InstallOptions{
				Source:     source,
				InstallDir: installDir,
				Force:      o.Force,
				DryRun:     o.DryRun,
				Platform:   platform,
				ProxyEnv:   proxyEnv(),
				Logf:       logf,
			})
			actions = append(actions, act)
			if ierr != nil {
				installFailed = true
				if firstErr == nil {
					firstErr = ierr
				}
			} else if !o.DryRun && act.Status == "ok" && act.Source == deps.SourceGithub && act.Path != "" && !act.ExistedBefore {
				if sha := tool.SHA256(platform); sha != "" {
					if rerr := artifacts.Record(artifacts.DefaultPath(), artifacts.Entry{
						Type: artifacts.KindTool, Path: act.Path, Root: installDir,
						Node: n.Name, Address: n.Address, User: n.User, Port: n.Port,
						Local: isLocal, SHA256: sha,
					}); rerr != nil {
						fmt.Fprintln(errw, "snc: warning: record artifact:", rerr)
					}
				}
			}
			// Re-probe after the action so the table reflects the final state.
			res := deps.Probe(ctx, exec, probeTool, platform)
			dn.Tools = append(dn.Tools, DepsToolJSON{
				Name: tool.Name, Required: res.Required, Found: res.Found, Status: res.Status, Path: res.Path,
			})
		}
		_ = exec.Close()
		dnodes = append(dnodes, dn)
	}

	summary := DepsSummaryJSON{}
	for _, n := range dnodes {
		for _, t := range n.Tools {
			countTool(&summary, t.Status)
		}
	}
	rep := DepsJSON{
		SchemaVersion: SchemaVersion,
		Scenario:      sc.Metadata.Name,
		Plugins:       nonNil(pluginNames),
		Dependencies:  depReqs(tools),
		Nodes:         dnodes,
		Summary:       summary,
		Actions:       actions,
	}
	if o.JSON {
		writeJSONOut(out, rep)
	} else {
		fmt.Fprintf(out, "scenario %s · plugins: %s\n", sc.Metadata.Name, strings.Join(pluginNames, ", "))
		mode := "install"
		if o.DryRun {
			mode = "dry-run"
		}
		fmt.Fprintf(out, "actions (%s):\n", mode)
		for _, a := range actions {
			line := fmt.Sprintf("  %-18s %-14s %-6s %-9s", a.Node, a.Tool, nonEmptyDash(a.Source), a.Status)
			if len(a.Command) > 0 {
				line += " " + strings.Join(a.Command, " ")
			}
			if a.Detail != "" {
				line += "  (" + a.Detail + ")"
			}
			fmt.Fprintln(out, line)
		}
		fmt.Fprintln(out, "result:")
		printToolTable(out, dnodes)
		fmt.Fprintf(out, "summary: %d ok · %d missing · %d outdated · %d errors\n",
			summary.OK, summary.Missing, summary.Outdated, summary.Errors)
	}

	if !o.DryRun && (summary.Missing > 0 || summary.Outdated > 0) {
		installFailed = true
	}
	if sshFailures > 0 {
		if firstErr != nil {
			fmt.Fprintln(errw, "snc: error:", firstErr)
		}
		return 2
	}
	if installFailed || summary.Errors > 0 {
		return 1
	}
	return 0
}

func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func writeJSONOut(w io.Writer, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintln(w, `{"error":"encode"}`)
		return
	}
	fmt.Fprintln(w, string(data))
}

// proxyEnv passes the well-known proxy variables through to installers.
func proxyEnv() map[string]string {
	out := map[string]string{}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "ALL_PROXY", "all_proxy"} {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			out[k] = v
		}
	}
	return out
}

// sortedReqs is a small helper used by tests and diagnostics.
func sortedReqs(reqs []plugin.Requirement) []string {
	out := make([]string, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, r.Name)
	}
	sort.Strings(out)
	return out
}
