package pluginrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/artifacts"
	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/deps"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// ExternalPlugin is a runtime-loaded plugin backed by a platform binary
// executed on each target node.
type ExternalPlugin struct {
	entry    PluginEntry
	desc     plugin.Descriptor
	criteria criteria.Criteria
	Source   string
	RepoURL  string
	binaries map[string]plugin.Binary
}

// Descriptor implements plugin.Plugin.
func (p *ExternalPlugin) Descriptor() plugin.Descriptor { return p.desc }

// DefaultCriteria implements the default criteria provider used by app.LoadCriteria.
func (p *ExternalPlugin) DefaultCriteria() criteria.Criteria {
	if p.criteria.Spec.Checks == nil {
		return criteria.Criteria{}
	}
	return p.criteria
}

// Binary implements plugin.BinaryProvider.
func (p *ExternalPlugin) Binary(platform string) (plugin.Binary, bool) {
	b, ok := p.binaries[platform]
	return b, ok
}

// Entry returns the catalog entry of the plugin.
func (p *ExternalPlugin) Entry() PluginEntry { return p.entry }

// Describe implements plugin.Describer. It asks the host-platform plugin
// binary; if the binary is not installed for the control host (e.g. only
// linux assets on another OS) it falls back to the catalog description.
func (p *ExternalPlugin) Describe(options map[string]any, duration time.Duration) string {
	host := runtime.GOOS + "/" + runtime.GOARCH
	b, ok := p.binaries[host]
	if !ok {
		return p.entry.Description
	}
	if _, err := os.Stat(b.Path); err != nil {
		return p.entry.Description
	}
	req := plugin.Request{
		ProtocolVersion: plugin.ProtocolVersion,
		Profile:         plugin.Profile(""),
		Duration:        duration,
		Options:         options,
	}
	enc, err := plugin.EncodeRequest(req)
	if err != nil {
		return p.entry.Description
	}
	cmd := exec.Command(b.Path, "describe")
	cmd.Env = append(os.Environ(), "SNC_REQUEST_B64="+enc)
	out, err := cmd.Output()
	if err != nil {
		return p.entry.Description
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return p.entry.Description
	}
	return s
}

// Collect implements plugin.Plugin: it launches the plugin binary on the
// target node through env.Exec and consumes its NDJSON event stream over
// stdout (request passed via SNC_REQUEST_B64).
func (p *ExternalPlugin) Collect(ctx context.Context, env *plugin.Env) (plugin.Data, error) {
	if env.PluginBinary == "" {
		return plugin.Data{}, fmt.Errorf("plugin %s: no plugin binary path on node %s", p.desc.Name, env.Node.Name)
	}
	req := plugin.Request{
		ProtocolVersion: plugin.ProtocolVersion,
		Node:            env.Node.Name,
		Profile:         env.Profile,
		Duration:        env.Duration,
		Options:         env.Options,
		RunID:           env.RunID,
		IsControl:       env.IsControl,
	}
	enc, err := plugin.EncodeRequest(req)
	if err != nil {
		return plugin.Data{}, err
	}
	var (
		mu       sync.Mutex
		data     plugin.Data
		gotRes   bool
		evErr    string
		parseErr error
	)
	onLine := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		var ev plugin.Event
		if err := jsonUnmarshal([]byte(line), &ev); err != nil {
			mu.Lock()
			if parseErr == nil {
				parseErr = fmt.Errorf("invalid plugin output line: %v", err)
			}
			mu.Unlock()
			return
		}
		mu.Lock()
		switch ev.Type {
		case plugin.EventMetric:
			mu.Unlock()
			if env.Report != nil {
				env.Report(ev.Metric, ev.Value)
			}
			return
		case plugin.EventLabel:
			if data.Labels == nil {
				data.Labels = map[string]string{}
			}
			data.Labels[ev.Key] = ev.Text
		case plugin.EventEvidence:
			data.Evidence = ev.Text
		case plugin.EventLog:
			msg := ev.Message
			mu.Unlock()
			if env.Logf != nil {
				env.Logf("%s", msg)
			}
			return
		case plugin.EventResult:
			if ev.Data != nil {
				data = *ev.Data
			}
			gotRes = true
		case plugin.EventError:
			evErr = ev.Message
		}
		mu.Unlock()
	}
	h, err := env.Exec.Start(ctx, []string{env.PluginBinary, "collect"}, node.RunOptions{
		Sudo: true,
		Env:  map[string]string{"SNC_REQUEST_B64": enc},
	}, onLine)
	if err != nil {
		return plugin.Data{}, fmt.Errorf("plugin %s: start on node %s: %w", p.desc.Name, env.Node.Name, err)
	}
	res := h.Wait()
	mu.Lock()
	defer mu.Unlock()
	if evErr != "" {
		return plugin.Data{}, fmt.Errorf("plugin %s on node %s: %s", p.desc.Name, env.Node.Name, evErr)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg != "" {
			return plugin.Data{}, fmt.Errorf("plugin %s on node %s exited %d: %s", p.desc.Name, env.Node.Name, res.ExitCode, msg)
		}
		return plugin.Data{}, fmt.Errorf("plugin %s on node %s exited %d", p.desc.Name, env.Node.Name, res.ExitCode)
	}
	if parseErr != nil {
		return plugin.Data{}, fmt.Errorf("plugin %s: %w", p.desc.Name, parseErr)
	}
	if !gotRes {
		return plugin.Data{}, fmt.Errorf("plugin %s on node %s produced no result", p.desc.Name, env.Node.Name)
	}
	return data, nil
}

// Analyze implements plugin.Plugin using the SDK default rule evaluation.
func (p *ExternalPlugin) Analyze(ctx context.Context, data plugin.Data, c criteria.Criteria) ([]plugin.Finding, error) {
	if len(data.Pairs) > 0 {
		return plugin.FindingsFromPairs(data.Pairs), nil
	}
	b := plugin.Base{Desc: p.desc}
	return b.Analyze(ctx, data, c)
}

// Judge implements plugin.Plugin using the SDK default aggregation.
func (p *ExternalPlugin) Judge(ctx context.Context, findings []plugin.Finding, c criteria.Criteria) (plugin.Verdict, error) {
	b := plugin.Base{Desc: p.desc}
	return b.Judge(ctx, findings, c)
}

// Manager loads registered plugin repositories and their cached catalogs and
// resolves runtime-loaded plugins.
type Manager struct {
	ConfigDir string
	DataDir   string
	repos     []Repo
	plugins   []*ExternalPlugin
	byName    map[string]*ExternalPlugin
	manifests map[string]*deps.Manifest
}

// NewManager constructs a Manager for the given XDG directories (empty
// values use the defaults from ConfigDir/DataDir).
func NewManager(configDir, dataDir string) (*Manager, error) {
	if configDir == "" {
		configDir = ConfigDir()
	}
	if dataDir == "" {
		dataDir = DataDir()
	}
	m := &Manager{ConfigDir: configDir, DataDir: dataDir, byName: map[string]*ExternalPlugin{}, manifests: map[string]*deps.Manifest{}}
	repos, err := LoadRegistry(RegistryPath(configDir))
	if err != nil {
		return nil, err
	}
	m.repos = repos
	if err := m.reload(); err != nil {
		return nil, err
	}
	return m, nil
}

// DefaultManager uses the XDG default directories.
func DefaultManager() (*Manager, error) { return NewManager("", "") }

// CatalogPath returns the cached catalog path for a repo.
func (m *Manager) CatalogPath(repoName string) string {
	return filepath.Join(m.DataDir, repoName, "catalog.yaml")
}

// ManifestPath returns the cached tools manifest path for a repo.
func (m *Manager) ManifestPath(repoName string) string {
	return filepath.Join(m.DataDir, repoName, "manifest.json")
}

// BinaryPath returns the installed path of a plugin binary for a platform.
func (m *Manager) binaryPath(repoName string, e PluginEntry, platform string, a Asset) string {
	return filepath.Join(m.DataDir, repoName, e.Name, e.Version, filepath.FromSlash(platform), a.File)
}

func (m *Manager) reload() error {
	m.plugins = nil
	m.byName = map[string]*ExternalPlugin{}
	m.manifests = map[string]*deps.Manifest{}
	for _, repo := range m.repos {
		catPath := m.CatalogPath(repo.Name)
		raw, err := os.ReadFile(catPath)
		if errors.Is(err, os.ErrNotExist) {
			continue // repo not fetched yet (run snc plugins update)
		}
		if err != nil {
			return fmt.Errorf("read cached catalog for repo %q: %w", repo.Name, err)
		}
		cat, err := ParseCatalog(raw)
		if err != nil {
			return fmt.Errorf("cached catalog for repo %q: %w", repo.Name, err)
		}
		manRaw, merr := os.ReadFile(m.ManifestPath(repo.Name))
		if merr == nil {
			man, perr := deps.ParseManifest(manRaw)
			if perr != nil {
				return fmt.Errorf("cached manifest for repo %q: %w", repo.Name, perr)
			}
			m.manifests[repo.Name] = man
		} else if !errors.Is(merr, os.ErrNotExist) {
			return fmt.Errorf("read cached manifest for repo %q: %w", repo.Name, merr)
		}
		for _, e := range cat.Plugins {
			if prev, ok := m.byName[e.Name]; ok {
				return fmt.Errorf("plugin %q is provided by both repo %q and repo %q", e.Name, prev.Source, repo.Name)
			}
			ep := m.buildPlugin(repo, cat, e)
			m.plugins = append(m.plugins, ep)
			m.byName[e.Name] = ep
		}
	}
	sort.Slice(m.plugins, func(i, j int) bool {
		if m.plugins[i].desc.Order != m.plugins[j].desc.Order {
			return m.plugins[i].desc.Order < m.plugins[j].desc.Order
		}
		return m.plugins[i].desc.Name < m.plugins[j].desc.Name
	})
	return nil
}

func (m *Manager) buildPlugin(repo Repo, cat *Catalog, e PluginEntry) *ExternalPlugin {
	desc := plugin.Descriptor{
		Name:         e.Name,
		Category:     e.Category,
		Version:      e.Version,
		Description:  e.Description,
		Checks:       e.Checks,
		Requirements: e.Requirements,
		Defaults:     map[plugin.Profile]plugin.ProfileSpec{},
		Order:        e.Order,
		Pairwise:     e.Pairwise,
	}
	for k, v := range e.Defaults {
		desc.Defaults[plugin.Profile(k)] = v
	}
	ep := &ExternalPlugin{
		entry:    e,
		desc:     desc,
		Source:   repo.Name,
		RepoURL:  repo.Repo,
		binaries: map[string]plugin.Binary{},
	}
	if e.DefaultCriteria != nil {
		ep.criteria = *e.DefaultCriteria
		ep.criteria.Source = "plugin:" + e.Name
	}
	for platform, a := range e.Assets {
		ep.binaries[platform] = plugin.Binary{
			Path:     m.binaryPath(repo.Name, e, platform, a),
			SHA256:   a.SHA256,
			FileName: a.File,
		}
	}
	return ep
}

// Get implements plugin.Provider.
func (m *Manager) Get(name string) (plugin.Plugin, bool) {
	p, ok := m.byName[name]
	if !ok {
		return nil, false
	}
	return p, true
}

// List implements plugin.Provider.
func (m *Manager) List() []plugin.Descriptor {
	out := make([]plugin.Descriptor, 0, len(m.plugins))
	for _, p := range m.plugins {
		out = append(out, p.desc)
	}
	return out
}

// Installed returns all installed plugin entries together with their source repo.
type Installed struct {
	Entry   PluginEntry
	Source  string
	RepoURL string
}

// Installed returns all loaded plugins with repository metadata.
func (m *Manager) Installed() []Installed {
	out := make([]Installed, 0, len(m.plugins))
	for _, p := range m.plugins {
		out = append(out, Installed{Entry: p.entry, Source: p.Source, RepoURL: p.RepoURL})
	}
	return out
}

// LookupTool implements deps.ToolResolver: it resolves a tool from the
// manifest of the plugin repository that supplied the plugin.
func (m *Manager) LookupTool(pluginName, toolName string) (deps.ToolSource, bool) {
	p, ok := m.byName[pluginName]
	if !ok {
		return deps.ToolSource{}, false
	}
	man := m.manifests[p.Source]
	if man == nil {
		return deps.ToolSource{}, false
	}
	requires := false
	for _, r := range p.entry.Requirements {
		if r.Name == toolName {
			requires = true
			break
		}
	}
	if !requires {
		return deps.ToolSource{}, false
	}
	spec, ok := man.Tools[toolName]
	if !ok {
		return deps.ToolSource{}, false
	}
	repo, _ := m.repoByName(p.Source)
	return deps.ToolSource{Repo: p.Source, TokenEnv: repo.TokenEnv, Spec: spec}, true
}

// Repos returns the registered repositories.
func (m *Manager) Repos() []Repo {
	out := make([]Repo, len(m.repos))
	copy(out, m.repos)
	return out
}

// RepoResult is the result of add/update for one repository.
type RepoResult struct {
	Name       string   `json:"name"`
	Repo       string   `json:"repo"`
	Plugins    []string `json:"plugins"`
	Downloaded int      `json:"downloaded"`
	Updated    int      `json:"updated"`
	Skipped    int      `json:"skipped"`
	DryRun     bool     `json:"dryRun,omitempty"`
}

// AddRepo registers a plugin repository and downloads its plugin binaries.
func (m *Manager) AddRepo(ctx context.Context, rawRepo, name, branch string, dryRun bool) (*RepoResult, error) {
	ref, err := ParseRepo(rawRepo)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = RepoNameFor(ref)
	}
	if !validRepoName(name) {
		return nil, fmt.Errorf("invalid repository name %q", name)
	}
	if branch == "" {
		branch = "main"
	}
	for _, r := range m.repos {
		if r.Name == name {
			return nil, fmt.Errorf("%w: name %q", ErrRepoExists, name)
		}
		if r.Repo == ref.Raw || r.Repo == ref.Display {
			return nil, fmt.Errorf("%w: already registered as %q", ErrRepoExists, r.Name)
		}
	}
	repo := Repo{Name: name, Repo: ref.Raw, Branch: branch}
	return m.installRepo(ctx, repo, dryRun, true)
}

// UpdateRepos refreshes catalogs and downloads changed binaries for the named
// repositories (all when names is empty).
func (m *Manager) UpdateRepos(ctx context.Context, names []string, dryRun bool) ([]RepoResult, error) {
	targets := m.repos
	if len(names) > 0 {
		targets = nil
		for _, n := range names {
			r, ok := m.repoByName(n)
			if !ok {
				return nil, fmt.Errorf("%w: %s", ErrUnknownRepo, n)
			}
			targets = append(targets, r)
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	var results []RepoResult
	for _, r := range targets {
		res, err := m.installRepo(ctx, r, dryRun, false)
		if err != nil {
			return results, fmt.Errorf("repo %q: %w", r.Name, err)
		}
		results = append(results, *res)
	}
	return results, nil
}

func (m *Manager) repoByName(name string) (Repo, bool) {
	for _, r := range m.repos {
		if r.Name == name {
			return r, true
		}
	}
	return Repo{}, false
}

// installRepo fetches and validates one repo's catalog, downloads missing
// binaries and updates the cache/registry.
func (m *Manager) installRepo(ctx context.Context, repo Repo, dryRun bool, add bool) (*RepoResult, error) {
	raw, err := fetchRepoFile(ctx, repo, "catalog.yaml")
	if err != nil {
		return nil, fmt.Errorf("fetch catalog: %w", err)
	}
	cat, err := ParseCatalog(raw)
	if err != nil {
		return nil, err
	}
	manifestRaw, merr := fetchRepoFile(ctx, repo, "manifest.json")
	hasManifest := true
	if errors.Is(merr, ErrFileNotFound) {
		hasManifest = false
		manifestRaw = nil
	} else if merr != nil {
		return nil, fmt.Errorf("fetch manifest: %w", merr)
	} else if _, err := deps.ParseManifest(manifestRaw); err != nil {
		return nil, fmt.Errorf("repo %q: %w", repo.Name, err)
	}
	// Conflict check against other registered repos.
	for _, other := range m.repos {
		if other.Name == repo.Name {
			continue
		}
		opath := m.CatalogPath(other.Name)
		oraw, err := os.ReadFile(opath)
		if err != nil {
			continue
		}
		ocat, err := ParseCatalog(oraw)
		if err != nil {
			continue
		}
		for _, op := range ocat.Plugins {
			for _, np := range cat.Plugins {
				if op.Name == np.Name {
					return nil, fmt.Errorf("plugin %q conflicts with repo %q (%s)", np.Name, other.Name, other.Repo)
				}
			}
		}
	}
	res := &RepoResult{Name: repo.Name, Repo: repo.Repo, DryRun: dryRun}
	var written []string
	rollback := func() {
		for _, p := range written {
			_ = os.Remove(p)
		}
	}
	record := func(path string, sha string, size int64, root string, existedBefore bool) error {
		return artifacts.Record(artifacts.DefaultPath(), artifacts.Entry{
			Type: artifacts.KindPlugin, Path: path, Root: root, SHA256: sha, Size: size, ExistedBefore: existedBefore,
		})
	}
	rollbackLedger := func() {
		// best effort: remove ledger entries for files written by this attempt
		_ = artifacts.Remove(artifacts.DefaultPath(), func(e artifacts.Entry) bool {
			for _, p := range written {
				if e.Type == artifacts.KindPlugin && e.Path == p {
					return true
				}
			}
			return false
		})
	}
	token := repoToken(repo)
	for _, e := range cat.Plugins {
		res.Plugins = append(res.Plugins, e.Name)
		for _, platform := range e.Platforms {
			a, ok := e.Assets[platform]
			if !ok {
				continue
			}
			dest := m.binaryPath(repo.Name, e, platform, a)
			// Existing file with matching checksum: skip download.
			if sha, _, err := artifacts.HashFile(dest); err == nil && sha == a.SHA256 {
				res.Skipped++
				continue
			}
			src, err := assetSource(repo, cat, e, platform, a)
			if err != nil {
				return nil, err
			}
			if dryRun {
				if _, err := os.Stat(dest); err == nil {
					res.Updated++
				} else {
					res.Downloaded++
				}
				continue
			}
			data, err := downloadSource(ctx, src, token)
			if err != nil {
				rollback()
				rollbackLedger()
				return nil, fmt.Errorf("plugin %q %s: %w", e.Name, platform, err)
			}
			sum := sha256.Sum256(data)
			got := hex.EncodeToString(sum[:])
			if !strings.EqualFold(got, a.SHA256) {
				rollback()
				rollbackLedger()
				return nil, fmt.Errorf("plugin %q %s: sha256 mismatch (got %s, want %s)", e.Name, platform, got, a.SHA256)
			}
			_, statErr := os.Stat(dest)
			existedBefore := statErr == nil
			if err := writeFileAtomic(dest, data, 0o755); err != nil {
				rollback()
				rollbackLedger()
				return nil, fmt.Errorf("install plugin %q %s: %w", e.Name, platform, err)
			}
			written = append(written, dest)
			if err := record(dest, a.SHA256, int64(len(data)), filepath.Join(m.DataDir, repo.Name), existedBefore); err != nil {
				rollback()
				rollbackLedger()
				return nil, err
			}
			if existedBefore {
				res.Updated++
			} else {
				res.Downloaded++
			}
		}
	}
	if dryRun {
		return res, nil
	}
	// Cache the catalog.
	catPath := m.CatalogPath(repo.Name)
	_, catStatErr := os.Stat(catPath)
	if err := os.MkdirAll(filepath.Dir(catPath), 0o755); err != nil {
		rollback()
		return nil, err
	}
	if err := writeFileAtomic(catPath, raw, 0o644); err != nil {
		rollback()
		return nil, err
	}
	if err := record(catPath, sha256Hex(raw), int64(len(raw)), filepath.Join(m.DataDir, repo.Name), catStatErr == nil); err != nil {
		return nil, err
	}
	manPath := m.ManifestPath(repo.Name)
	if hasManifest {
		_, manStatErr := os.Stat(manPath)
		if err := writeFileAtomic(manPath, manifestRaw, 0o644); err != nil {
			rollback()
			return nil, err
		}
		if err := record(manPath, sha256Hex(manifestRaw), int64(len(manifestRaw)), filepath.Join(m.DataDir, repo.Name), manStatErr == nil); err != nil {
			return nil, err
		}
	} else {
		if err := os.Remove(manPath); err == nil {
			_ = artifacts.Remove(artifacts.DefaultPath(), func(e artifacts.Entry) bool {
				return e.Type == artifacts.KindPlugin && e.Path == manPath
			})
		} else if !errors.Is(err, os.ErrNotExist) {
			rollback()
			return nil, err
		}
	}
	// Register the repo on add.
	if add {
		newRepos := append(append([]Repo{}, m.repos...), repo)
		if err := SaveRegistry(RegistryPath(m.ConfigDir), newRepos); err != nil {
			rollback()
			return nil, err
		}
		m.repos = newRepos
	}
	if err := m.reload(); err != nil {
		return nil, err
	}
	return res, nil
}

// RemoveRepo removes a repository registration and its cached catalog. The
// downloaded plugin binaries stay on disk (clean them with `snc clean`) and
// the plugins from that repository are no longer available.
func (m *Manager) RemoveRepo(name string) error {
	if _, ok := m.repoByName(name); !ok {
		return fmt.Errorf("%w: %s", ErrUnknownRepo, name)
	}
	keep := make([]Repo, 0, len(m.repos))
	for _, r := range m.repos {
		if r.Name != name {
			keep = append(keep, r)
		}
	}
	if err := SaveRegistry(RegistryPath(m.ConfigDir), keep); err != nil {
		return err
	}
	catPath := m.CatalogPath(name)
	if err := os.Remove(catPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	manPath := m.ManifestPath(name)
	if err := os.Remove(manPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = artifacts.Remove(artifacts.DefaultPath(), func(e artifacts.Entry) bool {
		return e.Type == artifacts.KindPlugin && (e.Path == catPath || e.Path == manPath)
	})
	m.repos = keep
	return m.reload()
}

func fileSize(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size()
	}
	return 0
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".plugin-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
