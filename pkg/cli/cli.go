// Package cli builds the snc command line (cobra) on top of pkg/app.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/taylor840326/server-node-checker/pkg/app"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo"
	"github.com/taylor840326/server-node-checker/pkg/report"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/updatecheck"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

type exitError struct {
	code   int
	silent bool
	msg    string
}

func (e *exitError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return fmt.Sprintf("exit %d", e.code)
}

type globals struct {
	verbose bool
	quiet   bool
	noColor bool
	logFile string
}

const annotationUpdateChecked = "snc.update-checked"

// checkForUpdate is a variable so tests can stub the network call.
var checkForUpdate = updatecheck.Check

// upgradeToLatest is a variable so tests can stub the upgrade call.
var upgradeToLatest = updatecheck.Upgrade

// stderrIsTerminal is a variable so tests can simulate an interactive stderr.
var stderrIsTerminal = func() bool { return term.IsTerminal(int(os.Stderr.Fd())) }

// versionCheckOutput is the JSON form of `snc version --check|--upgrade`.
type versionCheckOutput struct {
	version.Info
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Upgraded        bool   `json:"upgraded,omitempty"`
	InstallPath     string `json:"installPath,omitempty"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	CheckedAt       string `json:"checkedAt,omitempty"`
	Source          string `json:"source,omitempty"`
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	root := NewRootCmd()
	err := root.Execute()
	code := exitCode(err)
	if code != 2 {
		maybeNotifyUpdate(root)
	}
	return code
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if !ee.silent && ee.msg != "" {
			fmt.Fprintln(os.Stderr, "snc: error:", ee.msg)
		}
		return ee.code
	}
	// Cobra flag / argument errors land here.
	fmt.Fprintln(os.Stderr, "snc: error:", err)
	fmt.Fprintln(os.Stderr, "run 'snc --help' for usage")
	return 2
}

// maybeNotifyUpdate prints a one-line notice to stderr when an interactive
// command finishes and a newer GitHub Release exists. Failures are silent and
// never affect the command's exit code.
func maybeNotifyUpdate(root *cobra.Command) {
	if root.Annotations[annotationUpdateChecked] == "true" {
		return
	}
	if updatecheck.Disabled() || !stderrIsTerminal() {
		return
	}
	if q, err := root.PersistentFlags().GetBool("quiet"); err == nil && q {
		return
	}
	if !autoNoticeRequested(os.Args) {
		return
	}
	res, err := checkForUpdate(context.Background(), version.Version, false)
	if err != nil || !res.UpdateAvailable {
		return
	}
	if msg := updatecheck.Notice(res); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
}

// autoNoticeRequested reports whether args look like an actual command (not
// help, shell completion or a bare root flag such as --version).
func autoNoticeRequested(args []string) bool {
	if len(args) < 2 {
		return false
	}
	if strings.HasPrefix(args[1], "-") {
		return false
	}
	switch args[1] {
	case "help", "completion", "__complete", "__completeNoDesc":
		return false
	}
	for _, a := range args[1:] {
		if a == "-h" || a == "--help" {
			return false
		}
	}
	return true
}

// NewRootCmd builds the root command.
func NewRootCmd() *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:           "snc",
		Short:         "Server Node Checker — stress and health checks for server nodes",
		Long:          "snc runs scriptable, bounded stress and health checks on server nodes\nand produces a verdict, a terminal console and a Markdown or JSON report.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Annotations:   map[string]string{},
		Version:       version.String(),
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if g.verbose && g.quiet {
				return &exitError{code: 2, msg: "-v/--verbose and -q/--quiet are mutually exclusive"}
			}
			if g.noColor || os.Getenv("NO_COLOR") != "" {
				lipgloss.SetColorProfile(termenv.Ascii)
			}
			return nil
		},
	}
	root.SetVersionTemplate("{{.Version}}\n")
	pf := root.PersistentFlags()
	pf.BoolVarP(&g.verbose, "verbose", "v", false, "verbose (debug) logging")
	pf.BoolVarP(&g.quiet, "quiet", "q", false, "only errors and the final summary")
	pf.BoolVar(&g.noColor, "no-color", false, "disable colored output")
	pf.StringVar(&g.logFile, "log-file", "", "write structured run logs to this file")

	root.AddCommand(newCheckCmd(g))
	root.AddCommand(newCleanCmd(g))
	root.AddCommand(newDepsCmd(g))
	root.AddCommand(newPluginsCmd(g))
	root.AddCommand(newScenariosCmd(g))
	root.AddCommand(newVersionCmd())
	return root
}

func stdinTTY() bool  { return term.IsTerminal(int(os.Stdin.Fd())) }
func stdoutTTY() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

func newCheckCmd(g *globals) *cobra.Command {
	opts := &app.CheckOptions{}
	var (
		durationStr  string
		sshTimeout   string
		sshPolicy    string
		reportFormat string
	)
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Run a scenario check",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.ScenarioArg == "" {
				return &exitError{code: 2, msg: "--scenario is required"}
			}
			if len(opts.SkipChecks) > 0 && len(opts.OnlyChecks) > 0 {
				return &exitError{code: 2, msg: "--skip-check and --only-check are mutually exclusive"}
			}
			if opts.InstallDeps && !opts.Yes && !opts.DryRun {
				return &exitError{code: 2, msg: "--install-deps requires --yes"}
			}
			if _, err := report.NormalizeFormat(reportFormat); err != nil {
				return &exitError{code: 2, msg: err.Error()}
			}
			if durationStr != "" {
				d, err := scenario.ParseDuration(durationStr)
				if err != nil {
					return &exitError{code: 2, msg: fmt.Sprintf("invalid --duration %q: %v", durationStr, err)}
				}
				if err := scenario.ValidateDuration(d); err != nil {
					return &exitError{code: 2, msg: err.Error()}
				}
				opts.Duration = d
			}
			if sshTimeout != "" {
				d, err := time.ParseDuration(sshTimeout)
				if err != nil {
					return &exitError{code: 2, msg: fmt.Sprintf("invalid --ssh-timeout %q: %v", sshTimeout, err)}
				}
				opts.SSH.Timeout = d
			}
			opts.SSH.HostKeyPolicy = sshPolicy
			opts.ReportFormat = reportFormat
			opts.Quiet = g.quiet
			opts.Verbose = g.verbose
			opts.LogFile = g.logFile
			opts.IsTTY = stdinTTY()
			opts.StdoutTTY = stdoutTTY()
			opts.Out = os.Stdout
			opts.Err = os.Stderr
			mgr, err := pluginrepo.DefaultManager()
			if err != nil {
				return &exitError{code: 2, msg: fmt.Sprintf("load plugin repositories: %v", err)}
			}
			opts.Plugins = mgr
			code := app.Run(cmd.Context(), opts)
			if code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&opts.ScenarioArg, "scenario", "s", "", "scenario name or YAML file path (required)")
	f.StringVar(&opts.ScenarioDir, "scenario-dir", "", "scenario search directory (highest priority)")
	f.StringVar(&opts.Profile, "profile", "", "profile (fast|durable); default is the scenario defaultProfile")
	f.StringVar(&durationStr, "duration", "", "override every check's duration (1m..168h)")
	f.StringArrayVar(&opts.CheckParams, "check-param", nil, "override a non-duration check option: <check>.<key>=<value>")
	f.StringVar(&opts.Config, "config", "", "node inventory YAML (only way to provide nodes)")
	f.StringArrayVar(&opts.Criteria, "criteria", nil, "user criteria YAML (repeatable, later wins)")
	f.StringArrayVar(&opts.SkipChecks, "skip-check", nil, "skip a check by name (repeatable)")
	f.StringArrayVar(&opts.OnlyChecks, "only-check", nil, "only run these checks (repeatable)")
	f.StringVar(&opts.SSH.User, "ssh-user", "", "SSH user")
	f.IntVar(&opts.SSH.Port, "ssh-port", 0, "SSH port")
	f.StringVar(&opts.SSH.Key, "ssh-key", "", "SSH private key path")
	f.StringVar(&sshTimeout, "ssh-timeout", "", "SSH dial timeout (e.g. 10s)")
	f.StringVar(&sshPolicy, "ssh-host-key-policy", "", "SSH host key policy: accept-new|strict")
	f.BoolVar(&opts.Yes, "yes", false, "confirm running stress checks (required)")
	f.BoolVar(&opts.DryRun, "dry-run", false, "print the plan without contacting any node")
	f.BoolVar(&opts.InstallDeps, "install-deps", false, "install missing dependencies during preflight (requires --yes)")
	f.BoolVar(&opts.FailFast, "fail-fast", false, "stop after the first failed check")
	f.IntVar(&opts.NodeConcurrency, "node-concurrency", 0, "max nodes stressed concurrently (0 = all)")
	f.StringVar(&opts.Output, "output", "", "report path, directory, or '-' for stdout")
	f.StringVar(&reportFormat, "report-format", "markdown", "report format: markdown|json")
	f.BoolVar(&opts.NoReport, "no-report", false, "do not write a report file")
	f.BoolVar(&opts.NoTUI, "no-tui", false, "disable the terminal console")
	f.BoolVar(&opts.Web, "web", false, "serve the read-only web console")
	f.StringVar(&opts.WebAddr, "web-addr", "127.0.0.1:8787", "web console listen address")
	f.StringVar(&opts.WebUser, "web-user", "admin", "web console user")
	f.StringVar(&opts.WebPassword, "web-password", "", "web console password (default: SNC_WEB_PASSWORD or random)")
	return cmd
}

func addDepsFlags(cmd *cobra.Command, o *app.DepsOptions, withInstall bool) {
	f := cmd.Flags()
	f.StringVarP(&o.ScenarioArg, "scenario", "s", "", "scenario name or YAML file path (required)")
	f.StringVar(&o.ScenarioDir, "scenario-dir", "", "scenario search directory")
	f.StringVar(&o.Config, "config", "", "node inventory YAML")
	f.StringVar(&o.SSH.User, "ssh-user", "", "SSH user")
	f.IntVar(&o.SSH.Port, "ssh-port", 0, "SSH port")
	f.StringVar(&o.SSH.Key, "ssh-key", "", "SSH private key path")
	var sshTimeout string
	f.StringVar(&sshTimeout, "ssh-timeout", "", "SSH dial timeout (e.g. 10s)")
	var sshPolicy string
	f.StringVar(&sshPolicy, "ssh-host-key-policy", "", "SSH host key policy: accept-new|strict")
	f.BoolVar(&o.JSON, "json", false, "machine-readable JSON output")
	if withInstall {
		f.BoolVar(&o.Yes, "yes", false, "confirm installing packages / binaries on the nodes (required)")
		f.BoolVar(&o.DryRun, "dry-run", false, "print planned actions without installing")
		f.BoolVar(&o.Force, "force", false, "reinstall even when already satisfied")
		f.StringVar(&o.InstallDir, "install-dir", "/usr/local/bin", "install directory for binary tools")
		f.StringVar(&o.DepsSource, "deps-source", "auto", "install source: auto|github|apt|dnf")
	}
	cmd.RunE = nil // set by caller after flags
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if o.ScenarioArg == "" {
			return &exitError{code: 2, msg: "--scenario is required"}
		}
		if sshTimeout != "" {
			d, err := time.ParseDuration(sshTimeout)
			if err != nil {
				return &exitError{code: 2, msg: fmt.Sprintf("invalid --ssh-timeout %q: %v", sshTimeout, err)}
			}
			o.SSH.Timeout = d
		}
		o.SSH.HostKeyPolicy = sshPolicy
		return nil
	}
}

func newCleanCmd(g *globals) *cobra.Command {
	opts := &app.CleanOptions{}
	var (
		sshTimeout string
		sshPolicy  string
	)
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Remove files and artifacts generated by snc",
		Long: "Remove artifacts recorded in snc's ledger: reports, log files, pulled\n" +
			"scenarios, leftover temp files, remote temp directories and tools\n" +
			"installed by snc. With no category flag all local categories are\n" +
			"selected. System packages, SSH known_hosts and pre-existing or\n" +
			"modified files are never removed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if sshTimeout != "" {
				d, err := time.ParseDuration(sshTimeout)
				if err != nil {
					return &exitError{code: 2, msg: fmt.Sprintf("invalid --ssh-timeout %q: %v", sshTimeout, err)}
				}
				opts.SSH.Timeout = d
			}
			opts.SSH.HostKeyPolicy = sshPolicy
			opts.IsTTY = stdinTTY()
			opts.Out = os.Stdout
			opts.Err = os.Stderr
			code := app.Clean(cmd.Context(), opts)
			if code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&opts.DryRun, "dry-run", false, "preview what would be removed without deleting anything")
	f.BoolVar(&opts.Yes, "yes", false, "confirm deletion (required unless --dry-run)")
	f.BoolVar(&opts.JSON, "json", false, "machine-readable JSON output")
	f.BoolVar(&opts.Force, "force", false, "also remove registered files modified since they were recorded")
	f.BoolVar(&opts.Reports, "reports", false, "clean only report JSON files")
	f.BoolVar(&opts.Logs, "logs", false, "clean only log files written via --log-file")
	f.BoolVar(&opts.Scenarios, "scenarios", false, "clean only pulled scenarios")
	f.BoolVar(&opts.Plugins, "plugins", false, "clean only downloaded plugin binaries and caches")
	f.BoolVar(&opts.Temp, "temp", false, "clean only leftover temp files and directories")
	f.BoolVar(&opts.Tools, "tools", false, "clean only external tools installed by snc")
	f.BoolVar(&opts.Remote, "remote", false, "also clean remote node artifacts (requires --config)")
	f.StringVar(&opts.Config, "config", "", "node inventory YAML (required with --remote)")
	f.StringVar(&opts.ScenarioDir, "scenario-dir", "", "scenario directory to scan for pulled scenarios")
	f.StringVar(&opts.SSH.User, "ssh-user", "", "SSH user")
	f.IntVar(&opts.SSH.Port, "ssh-port", 0, "SSH port")
	f.StringVar(&opts.SSH.Key, "ssh-key", "", "SSH private key path")
	f.StringVar(&sshTimeout, "ssh-timeout", "", "SSH dial timeout (e.g. 10s)")
	f.StringVar(&sshPolicy, "ssh-host-key-policy", "", "SSH host key policy: accept-new|strict")
	return cmd
}

func newDepsCmd(g *globals) *cobra.Command {
	depsCmd := &cobra.Command{
		Use:   "deps",
		Short: "Check or install the external tools a scenario needs",
	}
	common := func(o *app.DepsOptions) {
		o.Out = os.Stdout
		o.Err = os.Stderr
	}

	check := &cobra.Command{
		Use:   "check",
		Short: "Read-only probe of external dependencies on the nodes",
		Args:  cobra.NoArgs,
	}
	checkOpts := &app.DepsOptions{}
	addDepsFlags(check, checkOpts, false)
	check.RunE = func(cmd *cobra.Command, args []string) error {
		common(checkOpts)
		mgr, err := pluginrepo.DefaultManager()
		if err != nil {
			return &exitError{code: 2, msg: fmt.Sprintf("load plugin repositories: %v", err)}
		}
		checkOpts.Plugins = mgr
		code := app.DepsCheck(cmd.Context(), checkOpts)
		if code != 0 {
			return &exitError{code: code, silent: true}
		}
		return nil
	}

	install := &cobra.Command{
		Use:   "install",
		Short: "Install missing dependencies on the nodes (requires --yes)",
		Args:  cobra.NoArgs,
	}
	installOpts := &app.DepsOptions{}
	addDepsFlags(install, installOpts, true)
	install.RunE = func(cmd *cobra.Command, args []string) error {
		common(installOpts)
		mgr, err := pluginrepo.DefaultManager()
		if err != nil {
			return &exitError{code: 2, msg: fmt.Sprintf("load plugin repositories: %v", err)}
		}
		installOpts.Plugins = mgr
		code := app.DepsInstall(cmd.Context(), installOpts)
		if code != 0 {
			return &exitError{code: code, silent: true}
		}
		return nil
	}
	depsCmd.AddCommand(check, install)
	return depsCmd
}

func newPluginsCmd(g *globals) *cobra.Command {
	pluginsCmd := &cobra.Command{
		Use:   "plugins",
		Short: "Manage plugin repositories and inspect installed plugins",
	}
	listOpts := &app.PluginsOptions{}
	list := &cobra.Command{
		Use:   "list",
		Short: "List installed plugins and the repository they come from",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			listOpts.Out = os.Stdout
			listOpts.Err = os.Stderr
			if code := app.PluginsList(listOpts); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	list.Flags().BoolVar(&listOpts.Deps, "deps", false, "also list each plugin's dependencies")
	list.Flags().BoolVar(&listOpts.JSON, "json", false, "machine-readable JSON output")

	addOpts := &app.PluginRepoOptions{}
	add := &cobra.Command{
		Use:   "add <owner/repo | URL | local-dir>",
		Short: "Register a plugin repository and download its plugins",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			addOpts.Repo = args[0]
			addOpts.Out = os.Stdout
			addOpts.Err = os.Stderr
			if code := app.PluginsAdd(cmd.Context(), addOpts); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	add.Flags().StringVar(&addOpts.Name, "name", "", "repository name (default: derived from the repository URL)")
	add.Flags().StringVar(&addOpts.Branch, "branch", "main", "repository branch")
	add.Flags().BoolVar(&addOpts.DryRun, "dry-run", false, "fetch and validate the catalog without writing files")
	add.Flags().BoolVar(&addOpts.Yes, "yes", false, "confirm downloading plugin binaries (required unless --dry-run)")
	add.Flags().BoolVar(&addOpts.JSON, "json", false, "machine-readable JSON output")

	updOpts := &app.PluginRepoOptions{}
	upd := &cobra.Command{
		Use:   "update [name...]",
		Short: "Refresh catalogs and download updated plugin binaries",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			updOpts.Names = args
			updOpts.Out = os.Stdout
			updOpts.Err = os.Stderr
			if code := app.PluginsUpdate(cmd.Context(), updOpts); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	upd.Flags().BoolVar(&updOpts.DryRun, "dry-run", false, "check for updates without writing files")
	upd.Flags().BoolVar(&updOpts.Yes, "yes", false, "confirm downloading plugin binaries (required unless --dry-run)")
	upd.Flags().BoolVar(&updOpts.JSON, "json", false, "machine-readable JSON output")

	rmOpts := &app.PluginRepoOptions{}
	rm := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a plugin repository registration (downloaded files are kept)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rmOpts.Names = args
			rmOpts.Out = os.Stdout
			rmOpts.Err = os.Stderr
			if code := app.PluginsRemove(rmOpts); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	rm.Flags().BoolVar(&rmOpts.JSON, "json", false, "machine-readable JSON output")
	pluginsCmd.AddCommand(list, add, upd, rm)
	return pluginsCmd
}

func newScenariosCmd(g *globals) *cobra.Command {
	scenariosCmd := &cobra.Command{
		Use:   "scenarios",
		Short: "List, pull and inspect scenario definitions",
	}
	opts := &app.ScenariosOptions{}

	list := &cobra.Command{
		Use:   "list",
		Short: "List local scenarios (or the remote catalog with --remote)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Out = os.Stdout
			opts.Err = os.Stderr
			if code := app.ScenariosList(cmd.Context(), opts); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	list.Flags().StringVar(&opts.ScenarioDir, "scenario-dir", "", "scenario directory to scan")
	list.Flags().BoolVar(&opts.JSON, "json", false, "machine-readable JSON output")
	list.Flags().BoolVar(&opts.Remote, "remote", false, "query the remote scenario catalog")
	list.Flags().StringVar(&opts.Repo, "repo", "", "scenario repository (default: SNC_SCENARIO_REPO or the official one)")

	pullOpts := &app.ScenariosOptions{}
	pull := &cobra.Command{
		Use:   "pull [name...]",
		Short: "Download scenarios from the scenario repository",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			pullOpts.Names = args
			pullOpts.Out = os.Stdout
			pullOpts.Err = os.Stderr
			if code := app.ScenariosPull(cmd.Context(), pullOpts); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	pull.Flags().StringVar(&pullOpts.Repo, "repo", "", "scenario repository (default: SNC_SCENARIO_REPO or the official one)")
	pull.Flags().StringVar(&pullOpts.ScenarioDir, "scenario-dir", "", "target directory (default: ~/.config/snc/scenarios)")
	pull.Flags().BoolVar(&pullOpts.Force, "force", false, "overwrite locally modified scenarios")
	pull.Flags().BoolVar(&pullOpts.JSON, "json", false, "machine-readable JSON output")

	showOpts := &app.ScenariosOptions{}
	show := &cobra.Command{
		Use:   "show <name>",
		Short: "Show a scenario's metadata, profiles and checks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			showOpts.Out = os.Stdout
			showOpts.Err = os.Stderr
			if code := app.ScenariosShow(showOpts, args[0]); code != 0 {
				return &exitError{code: code, silent: true}
			}
			return nil
		},
	}
	show.Flags().StringVar(&showOpts.ScenarioDir, "scenario-dir", "", "scenario search directory")
	show.Flags().BoolVar(&showOpts.JSON, "json", false, "machine-readable JSON output")

	scenariosCmd.AddCommand(list, pull, show)
	return scenariosCmd
}

func newVersionCmd() *cobra.Command {
	var asJSON, check, upgrade bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print version information, check for, or upgrade to the latest release",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if check && upgrade {
				return &exitError{code: 2, msg: "--check and --upgrade are mutually exclusive"}
			}
			if check || upgrade {
				cmd.Root().Annotations[annotationUpdateChecked] = "true"
				ctx := cmd.Context()
				if ctx == nil {
					ctx = context.Background()
				}
				if upgrade {
					up, err := upgradeToLatest(ctx, version.Version)
					if err != nil {
						return &exitError{code: 1, msg: err.Error()}
					}
					if asJSON {
						return printVersionJSON(versionCheckOutput{
							Info:            version.Get(),
							LatestVersion:   up.LatestVersion,
							UpdateAvailable: up.UpdateAvailable,
							Upgraded:        up.Upgraded,
							InstallPath:     up.InstallPath,
							ReleaseURL:      up.ReleaseURL,
							CheckedAt:       up.CheckedAt,
							Source:          up.Source,
						})
					}
					fmt.Println(version.String())
					fmt.Printf("latest release: %s\n", up.LatestVersion)
					if up.Upgraded {
						fmt.Printf("upgraded: %s -> %s (%s)\n", up.CurrentVersion, up.LatestVersion, up.InstallPath)
						fmt.Println("run 'snc version' again to verify the new binary")
					} else {
						fmt.Printf("already up to date (%s)\n", up.LatestVersion)
					}
					return nil
				}
				res, err := checkForUpdate(ctx, version.Version, true)
				if err != nil {
					return &exitError{code: 1, msg: err.Error()}
				}
				if asJSON {
					return printVersionJSON(versionCheckOutput{
						Info:            version.Get(),
						LatestVersion:   res.LatestVersion,
						UpdateAvailable: res.UpdateAvailable,
						ReleaseURL:      res.ReleaseURL,
						CheckedAt:       res.CheckedAt,
						Source:          res.Source,
					})
				}
				fmt.Println(version.String())
				fmt.Printf("latest release: %s\n", res.LatestVersion)
				if res.UpdateAvailable {
					fmt.Printf("update available: %s (current %s)\n", res.LatestVersion, res.CurrentVersion)
					fmt.Println("upgrade: run 'snc version --upgrade'")
					if res.ReleaseURL != "" {
						fmt.Printf("release: %s\n", res.ReleaseURL)
					}
				} else {
					fmt.Println("snc is up to date")
				}
				return nil
			}
			if asJSON {
				data, err := json.MarshalIndent(version.Get(), "", "  ")
				if err != nil {
					return &exitError{code: 2, msg: err.Error()}
				}
				fmt.Println(string(data))
				return nil
			}
			fmt.Println(version.String())
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "machine-readable JSON output")
	cmd.Flags().BoolVar(&check, "check", false, "check GitHub Releases for a newer version")
	cmd.Flags().BoolVar(&upgrade, "upgrade", false, "download, verify and replace the current binary with the latest release")
	return cmd
}

func printVersionJSON(out versionCheckOutput) error {
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return &exitError{code: 2, msg: err.Error()}
	}
	fmt.Println(string(data))
	return nil
}

// keep node import used even if flags evolve
var _ = node.FlagOverrides{}
