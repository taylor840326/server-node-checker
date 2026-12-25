package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/pluginrepo"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

// ScenariosOptions carries the arguments of `snc scenarios ...`.
type ScenariosOptions struct {
	ScenarioDir string
	Repo        string
	JSON        bool
	Remote      bool
	Force       bool
	Names       []string
	Out         io.Writer
	Err         io.Writer
}

func (o *ScenariosOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

func (o *ScenariosOptions) errw() io.Writer {
	if o.Err != nil {
		return o.Err
	}
	return os.Stderr
}

type scenarioJSON struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Source        string `json:"source"`
	Path          string `json:"path,omitempty"`
	Description   string `json:"description"`
	MinSncVersion string `json:"minSncVersion,omitempty"`
	Shadowed      bool   `json:"shadowed,omitempty"`
}

type scenariosJSON struct {
	SchemaVersion string         `json:"schemaVersion"`
	Scenarios     []scenarioJSON `json:"scenarios"`
}

// ScenariosList implements `snc scenarios list` (local scan or --remote catalog).
func ScenariosList(ctx context.Context, o *ScenariosOptions) int {
	out, errw := o.out(), o.errw()
	if o.Remote {
		repo, err := scenario.ParseRepo(scenario.RepoURL(o.Repo))
		if err != nil {
			fmt.Fprintln(errw, "snc: error:", err)
			return 2
		}
		cat, _, err := repo.FetchCatalog(ctx)
		if err != nil {
			fmt.Fprintln(errw, "snc: error:", err)
			return 2
		}
		list := make([]scenarioJSON, 0, len(cat.Scenarios))
		for _, e := range cat.Scenarios {
			list = append(list, scenarioJSON{
				Name: e.Name, Version: e.Version, Source: "remote", Path: e.Path,
				Description: e.Description, MinSncVersion: e.MinSncVersion,
			})
		}
		if o.JSON {
			writeJSONOut(out, scenariosJSON{SchemaVersion: SchemaVersion, Scenarios: list})
			return 0
		}
		fmt.Fprintf(out, "%-16s %-10s %-8s %s\n", "NAME", "VERSION", "MIN_SNC", "DESCRIPTION")
		for _, e := range list {
			fmt.Fprintf(out, "%-16s %-10s %-8s %s\n", e.Name, e.Version, nonEmptyDash(e.MinSncVersion), e.Description)
		}
		return 0
	}

	entries, err := scenario.ListLocal(o.ScenarioDir)
	if err != nil {
		fmt.Fprintln(errw, "snc: error:", err)
		return 2
	}
	list := make([]scenarioJSON, 0, len(entries))
	for _, e := range entries {
		list = append(list, scenarioJSON{
			Name: e.Name, Version: e.Version, Source: e.Source, Path: e.Path,
			Description: e.Description, Shadowed: e.Shadowed,
		})
	}
	if o.JSON {
		writeJSONOut(out, scenariosJSON{SchemaVersion: SchemaVersion, Scenarios: list})
		return 0
	}
	fmt.Fprintf(out, "%-16s %-10s %-10s %s\n", "NAME", "VERSION", "SOURCE", "DESCRIPTION")
	for _, e := range list {
		src := e.Source
		if e.Shadowed {
			src = "shadowed"
		}
		fmt.Fprintf(out, "%-16s %-10s %-10s %s\n", e.Name, e.Version, src, e.Description)
	}
	if len(list) == 0 {
		fmt.Fprintln(errw, "no local scenarios found; run `snc scenarios pull` or pass --scenario-dir")
	}
	return 0
}

// ScenariosPull implements `snc scenarios pull [name...]`. Exit codes: 0 ok,
// 1 unknown scenario, 2 network / IO / usage error.
func ScenariosPull(ctx context.Context, o *ScenariosOptions) int {
	out, errw := o.out(), o.errw()
	repo, err := scenario.ParseRepo(scenario.RepoURL(o.Repo))
	if err != nil {
		fmt.Fprintln(errw, "snc: error:", err)
		return 2
	}
	target := o.ScenarioDir
	if target == "" {
		target = scenario.ConfigDir()
	}
	pulled, err := repo.Pull(ctx, o.Names, target, o.Force)
	if err != nil {
		fmt.Fprintln(errw, "snc: error:", err)
		if strings.Contains(err.Error(), "unknown scenario") {
			return 1
		}
		return 2
	}
	recordPulledScenarios(errw, target, pulled)
	if o.JSON {
		writeJSONOut(out, map[string]any{
			"schemaVersion": SchemaVersion,
			"dir":           target,
			"pulled":        nonNil(pulled),
		})
		return 0
	}
	for _, n := range pulled {
		fmt.Fprintf(out, "pulled %s -> %s\n", n, target)
	}
	if len(pulled) == 0 {
		fmt.Fprintln(out, "no scenarios pulled")
	}
	return 0
}

// ScenariosShow implements `snc scenarios show <name>`. Exit codes: 0 ok,
// 1 scenario not found, 2 load / IO error.
func ScenariosShow(o *ScenariosOptions, name string) int {
	out, errw := o.out(), o.errw()
	path, _, err := scenario.Resolve(name, o.ScenarioDir)
	if err != nil {
		fmt.Fprintln(errw, "snc: error:", err)
		return 1
	}
	sc, err := scenario.Load(path)
	if err != nil {
		fmt.Fprintln(errw, "snc: error:", err)
		return 2
	}
	if sc.Metadata.MinSncVersion != "" {
		if verr := scenario.CheckMinVersion(sc.Metadata.MinSncVersion, version.Version); verr != nil {
			fmt.Fprintln(errw, "snc: error:", verr)
			return 1
		}
	}
	if o.JSON {
		writeJSONOut(out, struct {
			*scenario.Scenario
			CriteriaPath string `json:"criteriaPath,omitempty"`
		}{sc, sc.CriteriaPath()})
		return 0
	}
	fmt.Fprintf(out, "name        %s\n", sc.Metadata.Name)
	fmt.Fprintf(out, "version     %s\n", sc.Metadata.Version)
	if sc.Metadata.Description != "" {
		fmt.Fprintf(out, "description %s\n", sc.Metadata.Description)
	}
	if sc.Metadata.MinSncVersion != "" {
		fmt.Fprintf(out, "minSnc      %s\n", sc.Metadata.MinSncVersion)
	}
	fmt.Fprintf(out, "path        %s\n", sc.Path)
	fmt.Fprintf(out, "profile     default=%s\n", sc.Spec.DefaultProfile)
	for _, p := range sc.ProfileNames() {
		dur := sc.Spec.Profiles[p].DefaultDuration
		fmt.Fprintf(out, "  profile %-8s defaultDuration=%s\n", p, dur)
	}
	fmt.Fprintln(out, "checks")
	for _, c := range sc.Spec.Checks {
		state := "enabled"
		if !c.IsEnabled() {
			state = "disabled"
		}
		fmt.Fprintf(out, "  %-14s plugin=%-12s %s\n", c.Name, c.Plugin, state)
		for _, p := range sc.ProfileNames() {
			if d, derr := sc.ResolveDuration(c, p); derr == nil && d > 0 {
				fmt.Fprintf(out, "    %-8s %s\n", p, scenario.FormatDuration(d))
			}
		}
	}
	if cp := sc.CriteriaPath(); cp != "" {
		fmt.Fprintf(out, "criteria    %s\n", cp)
	} else {
		fmt.Fprintln(out, "criteria    (none, plugin defaults)")
	}
	return 0
}

func (o *PluginsOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}

func (o *PluginsOptions) errw() io.Writer {
	if o.Err != nil {
		return o.Err
	}
	return os.Stderr
}

// PluginsOptions carries the arguments of `snc plugins list`.
type PluginsOptions struct {
	Deps bool
	JSON bool
	Out  io.Writer
	Err  io.Writer
	// Manager overrides the default plugin repository manager (tests).
	Manager *pluginrepo.Manager
}

type pluginDepJSON struct {
	Name       string   `json:"name"`
	MinVersion string   `json:"minVersion"`
	Platforms  []string `json:"platforms,omitempty"`
	Apt        string   `json:"apt,omitempty"`
	Dnf        string   `json:"dnf,omitempty"`
}

type pluginJSON struct {
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Source       string          `json:"source"`
	Repo         string          `json:"repo"`
	RepoURL      string          `json:"repoUrl"`
	Description  string          `json:"description"`
	Checks       []string        `json:"checks"`
	Dependencies []pluginDepJSON `json:"dependencies,omitempty"`
}

type pluginsJSON struct {
	SchemaVersion string       `json:"schemaVersion"`
	Plugins       []pluginJSON `json:"plugins"`
}

func pluginManager(o *PluginsOptions) (*pluginrepo.Manager, error) {
	if o.Manager != nil {
		return o.Manager, nil
	}
	return pluginrepo.DefaultManager()
}

// PluginsList implements `snc plugins list`.
func PluginsList(o *PluginsOptions) int {
	out, errw := o.out(), o.errw()
	mgr, err := pluginManager(o)
	if err != nil {
		fmt.Fprintln(errw, "snc: error:", err)
		return 2
	}
	installed := mgr.Installed()
	list := make([]pluginJSON, 0, len(installed))
	for _, it := range installed {
		d := it.Entry
		pj := pluginJSON{
			Name: d.Name, Version: d.Version, Source: it.Source, Repo: it.RepoURL, RepoURL: it.RepoURL,
			Description: d.Description, Checks: nonNil(d.Checks),
		}
		if o.Deps {
			for _, r := range d.Requirements {
				pj.Dependencies = append(pj.Dependencies, pluginDepJSON{
					Name: r.Name, MinVersion: r.MinVersion, Platforms: r.Platforms, Apt: r.Apt, Dnf: r.Dnf,
				})
			}
		}
		list = append(list, pj)
	}
	if o.JSON {
		writeJSONOut(out, pluginsJSON{SchemaVersion: SchemaVersion, Plugins: list})
		return 0
	}
	if o.Deps {
		fmt.Fprintf(out, "%-14s %-9s %-12s %-40s %-44s %s\n", "NAME", "VERSION", "SOURCE", "REPO", "DESCRIPTION", "DEPENDENCIES")
		for _, p := range list {
			depsTxt := "-"
			if len(p.Dependencies) > 0 {
				parts := make([]string, 0, len(p.Dependencies))
				for _, r := range p.Dependencies {
					parts = append(parts, r.Name+" >= "+r.MinVersion)
				}
				depsTxt = strings.Join(parts, ", ")
			}
			fmt.Fprintf(out, "%-14s %-9s %-12s %-40s %-44s %s\n", p.Name, p.Version, p.Source, p.Repo, p.Description, depsTxt)
		}
		return 0
	}
	fmt.Fprintf(out, "%-14s %-9s %-12s %-40s %s\n", "NAME", "VERSION", "SOURCE", "REPO", "DESCRIPTION")
	for _, p := range list {
		fmt.Fprintf(out, "%-14s %-9s %-12s %-40s %s\n", p.Name, p.Version, p.Source, p.Repo, p.Description)
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "no plugins installed (add a plugin repository with `snc plugins add <owner/repo|url>`, then `snc plugins update`)")
	}
	return 0
}

// PluginRepoOptions carries options for `snc plugins add|update|remove`.
type PluginRepoOptions struct {
	Name    string
	Repo    string
	Branch  string
	Names   []string
	DryRun  bool
	Yes     bool
	JSON    bool
	Out     io.Writer
	Err     io.Writer
	Manager *pluginrepo.Manager
}

func (o *PluginRepoOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return os.Stdout
}
func (o *PluginRepoOptions) errw() io.Writer {
	if o.Err != nil {
		return o.Err
	}
	return os.Stderr
}

func pluginRepoFail(o *PluginRepoOptions, err error) int {
	fmt.Fprintln(o.errw(), "snc: error:", err)
	if errors.Is(err, pluginrepo.ErrUnknownRepo) || errors.Is(err, pluginrepo.ErrRepoExists) {
		return 1
	}
	return 2
}

type repoResultsJSON struct {
	SchemaVersion string                  `json:"schemaVersion"`
	Results       []pluginrepo.RepoResult `json:"results"`
}

func writeRepoResults(o *PluginRepoOptions, results []pluginrepo.RepoResult) {
	out := o.out()
	if o.JSON {
		if results == nil {
			results = []pluginrepo.RepoResult{}
		}
		writeJSONOut(out, repoResultsJSON{SchemaVersion: SchemaVersion, Results: results})
		return
	}
	for _, r := range results {
		fmt.Fprintf(out, "repo %s  %s  plugins=%d downloaded=%d updated=%d skipped=%d\n", r.Name, r.Repo, len(r.Plugins), r.Downloaded, r.Updated, r.Skipped)
		for _, pl := range r.Plugins {
			fmt.Fprintf(out, "  plugin %s\n", pl)
		}
	}
	if len(results) == 0 {
		fmt.Fprintln(out, "no plugin repositories registered")
	}
}

// PluginsAdd implements `snc plugins add <repo>`.
func PluginsAdd(ctx context.Context, o *PluginRepoOptions) int {
	mgr, err := pluginManager(&PluginsOptions{Manager: o.Manager})
	if err != nil {
		return pluginRepoFail(o, err)
	}
	if !o.DryRun && !o.Yes {
		// Preview what would be downloaded, then refuse to write without --yes.
		res, err := mgr.AddRepo(ctx, o.Repo, o.Name, o.Branch, true)
		if err != nil {
			return pluginRepoFail(o, err)
		}
		writeRepoResults(o, []pluginrepo.RepoResult{*res})
		fmt.Fprintln(o.errw(), "snc: error: downloading plugin binaries requires --yes (use --dry-run to preview)")
		return 2
	}
	res, err := mgr.AddRepo(ctx, o.Repo, o.Name, o.Branch, o.DryRun)
	if err != nil {
		return pluginRepoFail(o, err)
	}
	writeRepoResults(o, []pluginrepo.RepoResult{*res})
	return 0
}

// PluginsUpdate implements `snc plugins update [name...]`.
func PluginsUpdate(ctx context.Context, o *PluginRepoOptions) int {
	mgr, err := pluginManager(&PluginsOptions{Manager: o.Manager})
	if err != nil {
		return pluginRepoFail(o, err)
	}
	if !o.DryRun && !o.Yes {
		// Preview what would be updated, then refuse to write without --yes.
		results, err := mgr.UpdateRepos(ctx, o.Names, true)
		if err != nil {
			return pluginRepoFail(o, err)
		}
		writeRepoResults(o, results)
		fmt.Fprintln(o.errw(), "snc: error: downloading plugin binaries requires --yes (use --dry-run to preview)")
		return 2
	}
	results, err := mgr.UpdateRepos(ctx, o.Names, o.DryRun)
	if err != nil {
		return pluginRepoFail(o, err)
	}
	writeRepoResults(o, results)
	return 0
}

// PluginsRemove implements `snc plugins remove <name>`.
func PluginsRemove(o *PluginRepoOptions) int {
	out := o.out()
	mgr, err := pluginManager(&PluginsOptions{Manager: o.Manager})
	if err != nil {
		return pluginRepoFail(o, err)
	}
	name := o.Names[0]
	if err := mgr.RemoveRepo(name); err != nil {
		return pluginRepoFail(o, err)
	}
	if o.JSON {
		writeJSONOut(out, struct {
			SchemaVersion string `json:"schemaVersion"`
			Removed       string `json:"removed"`
		}{SchemaVersion: SchemaVersion, Removed: name})
		return 0
	}
	fmt.Fprintf(out, "removed plugin repository %s (downloaded plugin files are kept; remove them with `snc clean`)\n", name)
	return 0
}

// jsonMarshal is used by tests.
func jsonMarshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// recordPulledScenarios records the files written by `scenarios pull` so
// `snc clean` can remove them later.
func recordPulledScenarios(errw io.Writer, target string, pulled []string) {
	absTarget, err := filepath.Abs(target)
	if err != nil {
		fmt.Fprintln(errw, "snc: warning: record artifacts:", err)
		return
	}
	record := func(path string) {
		if err := artifacts.Record(artifacts.DefaultPath(), artifacts.Entry{
			Type: artifacts.KindScenario, Path: path, Root: absTarget,
		}); err != nil {
			fmt.Fprintln(errw, "snc: warning: record artifact:", err)
		}
	}
	record(filepath.Join(absTarget, "catalog.yaml"))
	for _, name := range pulled {
		sdir := filepath.Join(absTarget, name)
		entries, derr := os.ReadDir(sdir)
		if derr != nil {
			continue
		}
		for _, de := range entries {
			if de.IsDir() {
				continue
			}
			record(filepath.Join(sdir, de.Name()))
		}
	}
}
