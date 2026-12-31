// Package app wires CLI options to scenario loading, node resolution,
// criteria merging, the runner, the TUI / web console and report output.
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/api"
	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/deps"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/report"
	"github.com/taylor840326/server-node-checker/pkg/runner"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/state"
	"github.com/taylor840326/server-node-checker/pkg/tui"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

// SchemaVersion is the machine-readable output schema version.
const SchemaVersion = "1"

// ExitError carries a process exit code (2 = usage / environment / internal
// error, 1 = a scenario or dependency could not be satisfied).
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// Usagef builds a usage error (exit code 2).
func Usagef(format string, args ...any) error {
	return &ExitError{Code: 2, Err: fmt.Errorf(format, args...)}
}

// CodeOf maps an error to a process exit code.
func CodeOf(err error) int {
	if err == nil {
		return 0
	}
	var e *ExitError
	if errors.As(err, &e) {
		return e.Code
	}
	return 2
}

// LoadScenario resolves (path, <name>, --scenario-dir, env) and parses a
// scenario, checking minSncVersion.
func LoadScenario(arg, dirFlag string) (*scenario.Scenario, error) {
	path, searched, err := scenario.Resolve(arg, dirFlag)
	if err != nil {
		return nil, Usagef("%v\nsearched: %s\nhint: run `snc scenarios pull %s` or clone the scenario repository and pass --scenario-dir", err, strings.Join(searched, ", "), arg)
	}
	sc, err := scenario.Load(path)
	if err != nil {
		return nil, Usagef("%v", err)
	}
	if sc.Metadata.MinSncVersion != "" {
		if err := scenario.CheckMinVersion(sc.Metadata.MinSncVersion, version.Version); err != nil {
			return nil, Usagef("%v", err)
		}
	}
	return sc, nil
}

// LoadNodes resolves the target node list. With no --config only the local
// control node is used (D-18).
func LoadNodes(configPath string, ssh node.FlagOverrides) ([]node.Node, []node.DialConfig, error) {
	if configPath == "" {
		host, _ := os.Hostname()
		n, d := node.LocalControl(host)
		return []node.Node{n}, []node.DialConfig{d}, nil
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, nil, Usagef("cannot read --config %s: %v", configPath, err)
	}
	cfg, err := node.ParseConfig(data, configPath)
	if err != nil {
		return nil, nil, Usagef("invalid node config %s: %v", configPath, err)
	}
	nodes, dials, err := node.Resolve(cfg, ssh, "")
	if err != nil {
		return nil, nil, Usagef("invalid node config %s: %v", configPath, err)
	}
	return nodes, dials, nil
}

// defaultCriteriaProvider is implemented by plugins that ship default rules.
type defaultCriteriaProvider interface {
	DefaultCriteria() criteria.Criteria
}

// LoadCriteria merges default rules in precedence order plugin < scenario <
// user (--criteria files, later file wins). It returns the merged criteria and
// the human-readable source list.
func LoadCriteria(p plugin.Provider, sc *scenario.Scenario, userFiles []string) (criteria.Criteria, []string, error) {
	p = plugin.ProviderOf(p)
	merged := criteria.Criteria{
		APIVersion: "snc/v1",
		Kind:       "Criteria",
		Spec:       criteria.CriteriaSpec{Checks: map[string]criteria.CheckCriteria{}},
	}
	var sources []string

	for _, c := range sc.EnabledChecks() {
		pl, ok := p.Get(c.Plugin)
		if !ok {
			continue
		}
		dc, ok := pl.(defaultCriteriaProvider)
		if !ok {
			continue
		}
		base := dc.DefaultCriteria()
		// Plugin default rules are keyed by plugin name; re-key to the check
		// name when the scenario names the check differently.
		if c.Name != c.Plugin {
			rekeyed := map[string]criteria.CheckCriteria{}
			for k, v := range base.Spec.Checks {
				if k == c.Plugin {
					rekeyed[c.Name] = v
				} else {
					rekeyed[k] = v
				}
			}
			base.Spec.Checks = rekeyed
		}
		merged = criteria.Merge(merged, base, "plugin")
		sources = append(sources, "plugin:"+c.Plugin)
	}

	if p := sc.CriteriaPath(); p != "" {
		data, err := os.ReadFile(p)
		if err != nil {
			return merged, sources, Usagef("cannot read scenario criteria %s: %v", p, err)
		}
		c, err := criteria.ParseYAML(data, p)
		if err != nil {
			return merged, sources, Usagef("invalid scenario criteria %s: %v", p, err)
		}
		merged = criteria.Merge(merged, c, "scenario")
		sources = append(sources, "scenario:"+p)
	}

	for _, f := range userFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			return merged, sources, Usagef("cannot read --criteria %s: %v", f, err)
		}
		c, err := criteria.ParseYAML(data, f)
		if err != nil {
			return merged, sources, Usagef("invalid --criteria %s: %v", f, err)
		}
		merged = criteria.Merge(merged, c, "user")
		sources = append(sources, "user:"+f)
	}
	return merged, sources, nil
}

// ParseCheckParams parses `--check-param <check>.<key>=<value>` overrides.
// Values are typed (int, float, bool, else string); `<check>.duration` is
// rejected (use --duration).
func ParseCheckParams(params []string, sc *scenario.Scenario) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	if len(params) == 0 {
		return out, nil
	}
	names := map[string]bool{}
	for _, c := range sc.Spec.Checks {
		names[c.Name] = true
	}
	for _, raw := range params {
		eq := strings.Index(raw, "=")
		if eq <= 0 {
			return nil, Usagef("invalid --check-param %q (want <check>.<key>=<value>)", raw)
		}
		lhs, rhs := raw[:eq], raw[eq+1:]
		dot := strings.Index(lhs, ".")
		if dot <= 0 || dot == len(lhs)-1 {
			return nil, Usagef("invalid --check-param %q (want <check>.<key>=<value>)", raw)
		}
		check, key := lhs[:dot], lhs[dot+1:]
		if !names[check] {
			return nil, Usagef("--check-param: unknown check %q (available: %s)", check, strings.Join(sortedKeys(names), ", "))
		}
		if key == "duration" {
			return nil, Usagef("--check-param: %s.duration is not allowed; use --duration", check)
		}
		if rhs == "" {
			return nil, Usagef("--check-param %q: empty value", raw)
		}
		var v any = rhs
		trimmed := strings.TrimSpace(rhs)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var jv any
			if err := json.Unmarshal([]byte(trimmed), &jv); err != nil {
				return nil, Usagef("--check-param %q: invalid JSON value: %v", raw, err)
			}
			v = jv
		} else if iv, err := strconv.ParseInt(rhs, 10, 64); err == nil {
			v = iv
		} else if fv, err := strconv.ParseFloat(rhs, 64); err == nil {
			v = fv
		} else if bv, err := strconv.ParseBool(rhs); err == nil {
			v = bv
		}
		if out[check] == nil {
			out[check] = map[string]any{}
		}
		out[check][key] = v
	}
	return out, nil
}

// ApplyEnabledCheckParams applies `--check-param <check>.enabled=true|false`
// to the scenario's check list before filtering, so a check disabled by
// default (for example iperf2) can be enabled for one run. The `enabled`
// key is consumed here and removed from checkParams so plugins never see it.
func ApplyEnabledCheckParams(sc *scenario.Scenario, checkParams map[string]map[string]any) (*scenario.Scenario, error) {
	if len(checkParams) == 0 {
		return sc, nil
	}
	out := *sc
	out.Spec.Checks = append([]scenario.CheckSpec(nil), sc.Spec.Checks...)
	for i := range out.Spec.Checks {
		c := &out.Spec.Checks[i]
		params := checkParams[c.Name]
		if params == nil {
			continue
		}
		raw, ok := params["enabled"]
		if !ok {
			continue
		}
		b, ok := raw.(bool)
		if !ok {
			return nil, Usagef("--check-param %s.enabled must be true or false", c.Name)
		}
		c.Enabled = &b
		delete(params, "enabled")
	}
	return &out, nil
}

// FilterChecks applies --skip-check / --only-check to a scenario copy.
// Unknown check names are usage errors.
func FilterChecks(sc *scenario.Scenario, skip, only []string) (*scenario.Scenario, error) {
	enabled := sc.EnabledChecks()
	names := map[string]bool{}
	for _, c := range enabled {
		names[c.Name] = true
	}
	for _, v := range append(append([]string{}, skip...), only...) {
		if !names[v] {
			return nil, Usagef("unknown check %q (available: %s)", v, strings.Join(sortedKeys(names), ", "))
		}
	}
	keep := map[string]bool{}
	if len(only) > 0 {
		for _, v := range only {
			keep[v] = true
		}
	} else {
		for n := range names {
			keep[n] = true
		}
	}
	for _, v := range skip {
		delete(keep, v)
	}
	out := *sc
	out.Spec.Checks = make([]scenario.CheckSpec, 0, len(sc.Spec.Checks))
	for _, c := range sc.Spec.Checks {
		if c.IsEnabled() && !keep[c.Name] {
			disabled := false
			c.Enabled = &disabled
		}
		out.Spec.Checks = append(out.Spec.Checks, c)
	}
	return &out, nil
}

// PlanCheck is one check in a dry-run plan.
type PlanCheck struct {
	Name        string
	Plugin      string
	Description string
	Category    string
	Profile     string
	Duration    time.Duration
	Method      string
	Options     map[string]any
}

// Plan is the resolved description of a `snc check`.
type Plan struct {
	Scenario        *scenario.Scenario
	Profile         string
	Nodes           []node.Node
	Checks          []PlanCheck
	Dependencies    []plugin.Requirement
	CriteriaSources []string
}

// BuildPlan resolves checks, effective durations, methods and dependencies
// without touching any node.
func BuildPlan(p plugin.Provider, sc *scenario.Scenario, profile string, durationOverride time.Duration,
	checkParams map[string]map[string]any, nodes []node.Node, critSources []string) (*Plan, error) {
	p = plugin.ProviderOf(p)

	enabled := sc.EnabledChecks()
	hasConn := false
	for _, c := range enabled {
		if c.Plugin == "connectivity" || c.Name == "connectivity" {
			hasConn = true
		}
	}
	checks := enabled
	if !hasConn {
		checks = append([]scenario.CheckSpec{{Name: "connectivity", Plugin: "connectivity"}}, checks...)
	}

	plan := &Plan{Scenario: sc, Profile: profile, Nodes: nodes, CriteriaSources: critSources}
	seenPlugin := map[string]bool{}
	var descs []plugin.Descriptor
	for _, c := range checks {
		pl, ok := p.Get(c.Plugin)
		if !ok {
			return nil, Usagef("check %q refers to unknown plugin %q; run `snc plugins update --yes` to download plugins, or `snc plugins list` to see installed plugins", c.Name, c.Plugin)
		}
		desc := pl.Descriptor()
		if !seenPlugin[c.Plugin] {
			seenPlugin[c.Plugin] = true
			descs = append(descs, desc)
		}
		opts := map[string]any{}
		for k, v := range c.Options {
			opts[k] = v
		}
		for k, v := range checkParams[c.Name] {
			opts[k] = v
		}
		pc := PlanCheck{
			Name: c.Name, Plugin: c.Plugin, Description: desc.Description,
			Category: desc.Category, Profile: profile, Options: opts,
		}
		if c.Plugin != "connectivity" {
			dur := durationOverride
			if dur <= 0 {
				d, err := sc.ResolveDuration(c, profile)
				if err != nil {
					return nil, Usagef("%v", err)
				}
				dur = d
			}
			pc.Duration = dur
			if d, ok := pl.(plugin.Describer); ok {
				pc.Method = d.Describe(opts, dur)
			}
		}
		plan.Checks = append(plan.Checks, pc)
	}
	plan.Dependencies = deps.Collect(descs)
	return plan, nil
}

// PrintPlan writes the human-readable dry-run plan.
func PrintPlan(w io.Writer, p *Plan) {
	fmt.Fprintf(w, "Scenario   %s %s\n", p.Scenario.Metadata.Name, p.Scenario.Metadata.Version)
	if p.Scenario.Metadata.Description != "" {
		fmt.Fprintf(w, "           %s\n", p.Scenario.Metadata.Description)
	}
	fmt.Fprintf(w, "Profile    %s\n", p.Profile)
	fmt.Fprintf(w, "Nodes      %d\n", len(p.Nodes))
	for _, n := range p.Nodes {
		fmt.Fprintf(w, "  %-18s %-8s %s\n", n.Name, n.Role, n.Address)
	}
	if len(p.Dependencies) > 0 {
		fmt.Fprintln(w, "Dependencies")
		for _, r := range p.Dependencies {
			plats := ""
			if len(r.Platforms) > 0 {
				plats = "  (" + strings.Join(r.Platforms, ", ") + ")"
			}
			fmt.Fprintf(w, "  %s >= %s%s\n", r.Name, r.MinVersion, plats)
		}
	}
	fmt.Fprintln(w, "Checks")
	for i, c := range p.Checks {
		dur := "-"
		if c.Duration > 0 {
			dur = scenario.FormatDuration(c.Duration)
		}
		fmt.Fprintf(w, "  %d. %-14s %-6s %-10s %-8s  %s\n", i+1, c.Name, c.Category, c.Plugin, dur, c.Description)
		if c.Method != "" {
			fmt.Fprintf(w, "     $ %s\n", c.Method)
		}
	}
	if len(p.CriteriaSources) > 0 {
		fmt.Fprintln(w, "Criteria")
		for _, s := range p.CriteriaSources {
			fmt.Fprintf(w, "  %s\n", s)
		}
	}
	fmt.Fprintln(w, "(dry-run: no node was contacted, no command was executed)")
}

// CheckOptions carries everything `snc check` needs.
type CheckOptions struct {
	ScenarioArg     string
	ScenarioDir     string
	Profile         string
	Duration        time.Duration
	CheckParams     []string
	Config          string
	SSH             node.FlagOverrides
	Criteria        []string
	SkipChecks      []string
	OnlyChecks      []string
	Yes             bool
	DryRun          bool
	InstallDeps     bool
	DepsSource      string
	InstallDir      string
	FailFast        bool
	NodeConcurrency int
	Output          string
	ReportFormat    string
	NoReport        bool
	NoTUI           bool
	Web             bool
	WebAddr         string
	WebUser         string
	WebPassword     string
	Verbose         bool
	Quiet           bool
	Out             io.Writer
	Err             io.Writer
	IsTTY           bool // stdin is a terminal (interactive sudo prompt allowed)
	StdoutTTY       bool // stdout is a terminal (TUI console allowed)
	LogFile         string
	Plugins         plugin.Provider
}

func (o *CheckOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

func (o *CheckOptions) errw() io.Writer {
	if o.Err != nil {
		return o.Err
	}
	return os.Stderr
}

// Run executes `snc check` and returns the process exit code (0/1/2).
func Run(ctx context.Context, o *CheckOptions) int {
	out, errw := o.out(), o.errw()
	fail := func(err error) int {
		fmt.Fprintln(errw, "snc: error:", err)
		return CodeOf(err)
	}
	reportFormat, err := report.NormalizeFormat(o.ReportFormat)
	if err != nil {
		return fail(Usagef("%v", err))
	}

	sc, err := LoadScenario(o.ScenarioArg, o.ScenarioDir)
	if err != nil {
		return fail(err)
	}
	profile := o.Profile
	if profile == "" {
		profile = sc.Spec.DefaultProfile
	}
	if profile == "" {
		profile = "fast"
	}
	if !hasString(sc.ProfileNames(), profile) {
		return fail(Usagef("unknown profile %q (available: %s)", profile, strings.Join(sc.ProfileNames(), ", ")))
	}
	if o.Duration > 0 {
		if err := scenario.ValidateDuration(o.Duration); err != nil {
			return fail(Usagef("%v", err))
		}
	}
	checkParams, err := ParseCheckParams(o.CheckParams, sc)
	if err != nil {
		return fail(err)
	}
	sc, err = ApplyEnabledCheckParams(sc, checkParams)
	if err != nil {
		return fail(err)
	}
	filtered, err := FilterChecks(sc, o.SkipChecks, o.OnlyChecks)
	if err != nil {
		return fail(err)
	}
	prov := plugin.ProviderOf(o.Plugins)
	crit, critSources, err := LoadCriteria(prov, filtered, o.Criteria)
	if err != nil {
		return fail(err)
	}
	nodes, dials, err := LoadNodes(o.Config, o.SSH)
	if err != nil {
		return fail(err)
	}
	plan, err := BuildPlan(prov, filtered, profile, o.Duration, checkParams, nodes, critSources)
	if err != nil {
		return fail(err)
	}

	if o.DryRun {
		PrintPlan(out, plan)
		return 0
	}
	if !o.Yes {
		return fail(Usagef("refusing to run stress checks without --yes (preview with --dry-run)"))
	}

	startedAt := time.Now()
	runID := fmt.Sprintf("%s-%s", startedAt.Format("20060102-150405"), randomHex(2))
	st := state.NewStore(sc.Metadata.Name, sc.Metadata.Version, sc.Metadata.Description, profile)
	st.SetRunID(runID)

	sigCtx, sigStop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer sigStop()
	runCtx, cancelRun := context.WithCancel(sigCtx)
	defer cancelRun()

	// Web console (optional): listener first so a bind error is a clean exit 2.
	var webAddrShown string
	if o.Web {
		addr := o.WebAddr
		if addr == "" {
			addr = "127.0.0.1:8787"
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fail(Usagef("web console: cannot listen on %s: %v", addr, err))
		}
		pw := o.WebPassword
		if pw == "" {
			pw = os.Getenv("SNC_WEB_PASSWORD")
		}
		if pw == "" {
			pw = randomPassword()
		}
		user := o.WebUser
		if user == "" {
			user = "admin"
		}
		srv := api.New(st, api.Options{User: user, Password: pw, Addr: addr, Logger: log.New(errw, "", 0)})
		// Keep the listener for Serve; Serve closes it on ctx cancellation.
		go func() { _ = srv.Serve(sigCtx, ln) }()
		webAddrShown = addr
		fmt.Fprintf(errw, "Web console: http://%s  (user %s, password %s)\n", webAddrShown, user, pw)
	}

	var tuiProg *tui.Program
	askSudo := func(names []string) (string, bool, error) {
		if !o.IsTTY {
			return "", false, errors.New("no interactive terminal")
		}
		if tuiProg != nil {
			tuiProg.ReleaseTerminal()
			defer tuiProg.RestoreTerminal()
		}
		return promptSudo(os.Stdin, errw, names)
	}

	ropts := runner.Options{
		Scenario:        filtered,
		Profile:         profile,
		Nodes:           nodes,
		Dials:           dials,
		Criteria:        crit,
		RunID:           runID,
		Store:           st,
		StartedAt:       startedAt,
		Duration:        o.Duration,
		CheckOptions:    checkParams,
		FailFast:        o.FailFast,
		NodeConcurrency: o.NodeConcurrency,
		InstallDeps:     o.InstallDeps,
		DepsSource:      o.DepsSource,
		InstallDir:      o.InstallDir,
		AskSudo:         askSudo,
		LedgerPath:      artifacts.DefaultPath(),
		Plugins:         prov,
	}
	if !o.Quiet {
		ropts.Out = out
	}

	useTUI := o.IsTTY && o.StdoutTTY && !o.NoTUI && o.Output != "-"
	if useTUI {
		tuiProg = tui.NewProgram(st, cancelRun)
	} else {
		// Live FAIL/ERROR lines go to stderr even in quiet mode. In TUI mode
		// they are replayed after the terminal is restored instead.
		ropts.Err = errw
	}

	codeCh := make(chan int, 1)
	go func() { codeCh <- runner.Run(runCtx, ropts) }()

	if useTUI {
		if err := tuiProg.Run(); err != nil {
			fmt.Fprintln(errw, "snc: tui:", err)
		}
		tuiProg = nil
	}
	code := <-codeCh
	finishedAt := time.Now()

	// Report.
	outPath := ""
	if !o.NoReport {
		if o.Output == "-" {
			outPath = "-"
		} else {
			outPath = report.ResolveOutputPath(o.Output, sc.Metadata.Name, startedAt, reportFormat)
		}
	}
	if outPath != "" && outPath != "-" {
		st.Update(func(s *state.Snapshot) { s.Summary.ReportPath = outPath })
	}
	snap := st.Snapshot()
	rep := report.Build(snap, runID, startedAt, finishedAt)
	rep.ExitCode = code
	if outPath == "-" {
		data, mErr := report.Render(reportFormat, rep)
		if mErr != nil {
			fmt.Fprintln(errw, "snc: error: encode report:", mErr)
			code = 2
		} else {
			if _, wErr := out.Write(data); wErr != nil {
				fmt.Fprintln(errw, "snc: error: write report:", wErr)
				code = 2
			}
		}
	} else if outPath != "" {
		_, statErr := os.Stat(outPath)
		existed := statErr == nil
		if _, wErr := report.WriteReport(outPath, reportFormat, rep); wErr != nil {
			fmt.Fprintln(errw, "snc: error: write report:", wErr)
			code = 2
		} else if rErr := artifacts.Record(artifacts.DefaultPath(), artifacts.Entry{
			Type: artifacts.KindReport, Path: outPath, RunID: runID, ExistedBefore: existed,
		}); rErr != nil {
			fmt.Fprintln(errw, "snc: warning: record artifact:", rErr)
		}
	}

	// Non-TUI runs print each FAIL/ERROR line live via runner Options.Err.
	// TUI owns the terminal while running, so replay the completed run's
	// FAIL/ERROR lines here after it has been restored.
	if useTUI {
		for _, line := range report.FailureLines(rep) {
			fmt.Fprintln(errw, line)
		}
	}

	summary := report.SummaryText(rep)
	if outPath == "-" {
		fmt.Fprint(errw, summary)
	} else {
		fmt.Fprint(out, summary)
	}

	if o.LogFile != "" {
		_, statErr := os.Stat(o.LogFile)
		logExisted := statErr == nil
		if err := writeLogFile(o.LogFile, runID, snap.Logs); err != nil {
			fmt.Fprintln(errw, "snc: error: write log file:", err)
			if code == 0 {
				code = 2
			}
		} else if rErr := artifacts.Record(artifacts.DefaultPath(), artifacts.Entry{
			Type: artifacts.KindLog, Path: o.LogFile, RunID: runID, ExistedBefore: logExisted,
		}); rErr != nil {
			fmt.Fprintln(errw, "snc: warning: record artifact:", rErr)
		}
	}

	// The web console stays up after the run until Ctrl-C; it does not change
	// the run's exit code.
	if o.Web {
		fmt.Fprintf(errw, "Web console: http://%s  (run complete; press Ctrl-C to stop)\n", webAddrShown)
		if sigCtx.Err() == nil {
			<-sigCtx.Done()
		}
	}
	return code
}

func hasString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "0000"
	}
	return hex.EncodeToString(b)
}

func randomPassword() string { return randomHex(8) }

// writeLogFile appends the run's structured log lines as JSON Lines.
func writeLogFile(path, runID string, logs []state.LogEntry) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, l := range logs {
		rec := struct {
			RunID   string `json:"runId"`
			Time    string `json:"time"`
			Level   string `json:"level"`
			Message string `json:"message"`
		}{runID, l.Time, l.Level, l.Message}
		if err := enc.Encode(rec); err != nil {
			return err
		}
	}
	return nil
}
