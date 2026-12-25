// Package pluginrepo manages external plugin repositories: repository
// registration, catalog fetching/validation, platform binary installation,
// and plugin resolution for the check runner.
package pluginrepo

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Registry file constants.
const (
	ReposAPIVersion = "snc/v1"
	ReposKind       = "PluginRepos"
	OfficialName    = "official"
	DefaultRepo     = "taylor840326/server-node-checker-plugins"
)

// ErrUnknownRepo is returned when a repository name is not registered.
var ErrUnknownRepo = errors.New("unknown plugin repository")

// ErrRepoExists is returned when a repository name or URL is already registered.
var ErrRepoExists = errors.New("plugin repository already registered")

// Repo is one registered plugin repository.
type Repo struct {
	Name     string `yaml:"name" json:"name"`
	Repo     string `yaml:"repo" json:"repo"`
	Branch   string `yaml:"branch,omitempty" json:"branch,omitempty"`
	TokenEnv string `yaml:"tokenEnv,omitempty" json:"tokenEnv,omitempty"`
}

// ReposFile is the on-disk repos.yaml document.
type ReposFile struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Repos      []Repo `yaml:"repos"`
}

// ConfigDir returns the plugin repository configuration directory:
// $XDG_CONFIG_HOME/snc/plugins or ~/.config/snc/plugins.
func ConfigDir() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "snc", "plugins")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "snc", "plugins")
}

// DataDir returns the plugin binary/cache directory:
// $XDG_DATA_HOME/snc/plugins or ~/.local/share/snc/plugins.
func DataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "snc", "plugins")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "snc", "plugins")
}

// RegistryPath returns the repos.yaml path inside configDir.
func RegistryPath(configDir string) string {
	return filepath.Join(configDir, "repos.yaml")
}

// DefaultRepos returns the built-in registry: the official repository.
func DefaultRepos() []Repo {
	return []Repo{{Name: OfficialName, Repo: DefaultRepo, Branch: "main"}}
}

func validRepoName(n string) bool {
	if n == "" || len(n) > 64 || n == "." || n == ".." {
		return false
	}
	ok, _ := regexp.MatchString(`^[A-Za-z0-9][A-Za-z0-9._-]*$`, n)
	return ok
}

// LoadRegistry reads repos.yaml. A missing file yields the built-in default
// (official repository); an existing file is used as-is (so removing the
// official repository persists).
func LoadRegistry(path string) ([]Repo, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultRepos(), nil
	}
	if err != nil {
		return nil, err
	}
	var rf ReposFile
	if err := yaml.Unmarshal(data, &rf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if rf.APIVersion != ReposAPIVersion || rf.Kind != ReposKind {
		return nil, fmt.Errorf("%s: want apiVersion %s and kind %s", path, ReposAPIVersion, ReposKind)
	}
	seen := map[string]bool{}
	for i := range rf.Repos {
		r := &rf.Repos[i]
		r.Name = strings.TrimSpace(r.Name)
		r.Repo = strings.TrimSpace(r.Repo)
		if !validRepoName(r.Name) {
			return nil, fmt.Errorf("%s: invalid repository name %q", path, r.Name)
		}
		if r.Repo == "" {
			return nil, fmt.Errorf("%s: repository %q has empty repo", path, r.Name)
		}
		if seen[r.Name] {
			return nil, fmt.Errorf("%s: duplicate repository name %q", path, r.Name)
		}
		seen[r.Name] = true
	}
	if rf.Repos == nil {
		rf.Repos = []Repo{}
	}
	return rf.Repos, nil
}

// SaveRegistry atomically writes repos.yaml.
func SaveRegistry(path string, repos []Repo) error {
	rf := ReposFile{APIVersion: ReposAPIVersion, Kind: ReposKind, Repos: repos}
	if rf.Repos == nil {
		rf.Repos = []Repo{}
	}
	data, err := yaml.Marshal(&rf)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".repos-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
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

// RepoRef is the parsed form of a repository address.
type RepoRef struct {
	Raw     string
	Kind    string // "github" | "local"
	Owner   string
	Name    string
	Dir     string // local directory (abs)
	Display string // normalized display URL
}

// ParseRepo accepts owner/repo, GitHub https/ssh URLs, or a local directory
// path / file:// URL (local repositories are supported for offline tests).
func ParseRepo(raw string) (RepoRef, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return RepoRef{}, fmt.Errorf("plugin repository address is empty")
	}
	ref := RepoRef{Raw: raw}
	if strings.HasPrefix(s, "file://") {
		dir := strings.TrimPrefix(s, "file://")
		abs, err := filepath.Abs(dir)
		if err != nil {
			return ref, err
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return ref, fmt.Errorf("plugin repository directory %s does not exist", abs)
		}
		ref.Kind = "local"
		ref.Dir = abs
		ref.Display = "file://" + abs
		return ref, nil
	}
	if st, err := os.Stat(s); err == nil && st.IsDir() {
		abs, err := filepath.Abs(s)
		if err != nil {
			return ref, err
		}
		ref.Kind = "local"
		ref.Dir = abs
		ref.Display = "file://" + abs
		return ref, nil
	}
	t := strings.TrimSuffix(strings.TrimRight(s, "/"), ".git")
	if strings.HasPrefix(t, "git@github.com:") {
		t = "https://github.com/" + strings.TrimPrefix(t, "git@github.com:")
	}
	if strings.Contains(t, "github.com") {
		u, err := url.Parse(t)
		if err != nil {
			return ref, fmt.Errorf("invalid plugin repository %q: %w", raw, err)
		}
		p := strings.Trim(u.Path, "/")
		parts := strings.Split(p, "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			ref.Kind = "github"
			ref.Owner = parts[0]
			ref.Name = parts[1]
			ref.Display = "https://github.com/" + parts[0] + "/" + parts[1]
			return ref, nil
		}
		return ref, fmt.Errorf("invalid plugin repository %q (want owner/repo or a GitHub URL)", raw)
	}
	if strings.Contains(s, "://") {
		return ref, fmt.Errorf("unsupported plugin repository %q (only GitHub URLs and local directories are supported)", raw)
	}
	parts := strings.Split(t, "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" && !strings.HasPrefix(s, ".") {
		ref.Kind = "github"
		ref.Owner = parts[0]
		ref.Name = parts[1]
		ref.Display = "https://github.com/" + parts[0] + "/" + parts[1]
		return ref, nil
	}
	return ref, fmt.Errorf("invalid plugin repository %q (want owner/repo, a GitHub URL, or a local directory)", raw)
}

// RepoNameFor derives a default repository name from a parsed reference.
func RepoNameFor(ref RepoRef) string {
	var base string
	if ref.Kind == "local" {
		base = filepath.Base(ref.Dir)
	} else {
		base = ref.Name
	}
	re := regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	base = strings.Trim(re.ReplaceAllString(base, "_"), "._-")
	if base == "" {
		base = "repo"
	}
	if len(base) > 64 {
		base = base[:64]
	}
	return base
}
