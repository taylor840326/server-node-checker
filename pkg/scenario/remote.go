package scenario

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/taylor840326/server-node-checker/pkg/version"
)

// DefaultRepo is the public scenario repository (D-32).
const DefaultRepo = "https://github.com/taylor840326/server-node-scenarios"

// RepoURL resolves the scenario repository: flag > SNC_SCENARIO_REPO > default.
func RepoURL(flag string) string {
	if flag != "" {
		return flag
	}
	if v := os.Getenv("SNC_SCENARIO_REPO"); v != "" {
		return v
	}
	return DefaultRepo
}

// Catalog is the repository's catalog.yaml document.
type Catalog struct {
	APIVersion string         `yaml:"apiVersion" json:"apiVersion"`
	Kind       string         `yaml:"kind" json:"kind"`
	Scenarios  []CatalogEntry `yaml:"scenarios" json:"scenarios"`
}

// CatalogEntry is one scenario entry in catalog.yaml.
type CatalogEntry struct {
	Name          string `yaml:"name" json:"name"`
	Version       string `yaml:"version" json:"version"`
	Description   string `yaml:"description" json:"description"`
	MinSncVersion string `yaml:"minSncVersion,omitempty" json:"minSncVersion,omitempty"`
	Path          string `yaml:"path" json:"path"`
}

// Remote is a handle to a scenario repository (GitHub or a local directory).
type Remote struct {
	Raw    string
	Kind   string // "github" | "local"
	Owner  string
	Name   string
	Dir    string
	Branch string
}

// ParseRepo accepts owner/repo, a GitHub https/ssh URL, a local directory
// path or file:// URL (the local form exists for offline testing).
func ParseRepo(raw string) (*Remote, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = DefaultRepo
	}
	if strings.HasPrefix(s, "file://") {
		return &Remote{Raw: raw, Kind: "local", Dir: strings.TrimPrefix(s, "file://")}, nil
	}
	if st, err := os.Stat(s); err == nil && st.IsDir() {
		return &Remote{Raw: raw, Kind: "local", Dir: s}, nil
	}
	s = strings.TrimSuffix(strings.TrimRight(s, "/"), ".git")
	if i := strings.Index(s, "github.com:"); i >= 0 {
		s = s[i+len("github.com:"):]
	}
	if strings.Contains(s, "github.com") {
		if u, err := url.Parse(s); err == nil {
			s = strings.TrimPrefix(u.Path, "/")
		} else if i := strings.Index(s, "github.com/"); i >= 0 {
			s = s[i+len("github.com/"):]
		}
	}
	parts := strings.Split(s, "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
		return &Remote{Raw: raw, Kind: "github", Owner: parts[0], Name: parts[1], Branch: "main"}, nil
	}
	return nil, fmt.Errorf("invalid scenario repository %q (want owner/repo, a GitHub URL, or a local directory)", raw)
}

var httpClient = &http.Client{Timeout: 25 * time.Second}

// Fetch reads one file from the repository (relative path like catalog.yaml).
func (r *Remote) Fetch(ctx context.Context, rel string) ([]byte, error) {
	if r.Kind == "local" {
		return os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(rel)))
	}
	branches := []string{r.Branch}
	if r.Branch == "" || r.Branch == "main" {
		branches = []string{"main", "master"}
	}
	var lastErr error
	for _, br := range branches {
		u := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", r.Owner, r.Name, br, rel)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "snc/"+version.Version)
		if tok := os.Getenv("GITHUB_TOKEN"); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return body, nil
		}
		lastErr = fmt.Errorf("fetch %s: HTTP %d", u, resp.StatusCode)
		if resp.StatusCode != http.StatusNotFound {
			return nil, lastErr
		}
	}
	return nil, lastErr
}

// FetchCatalog downloads and parses catalog.yaml.
func (r *Remote) FetchCatalog(ctx context.Context) (*Catalog, []byte, error) {
	data, err := r.Fetch(ctx, "catalog.yaml")
	if err != nil {
		return nil, nil, fmt.Errorf("fetch catalog: %w", err)
	}
	var c Catalog
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, nil, fmt.Errorf("parse catalog: %w", err)
	}
	if len(c.Scenarios) == 0 {
		return nil, nil, errors.New("catalog has no scenarios")
	}
	return &c, data, nil
}

func safeName(n string) bool {
	return n != "" && !strings.ContainsAny(n, `/\`) && n != "." && n != ".."
}

// Pull downloads the named scenarios (all when names is empty) into targetDir.
// Existing scenario directories are refused unless force is set.
func (r *Remote) Pull(ctx context.Context, names []string, targetDir string, force bool) ([]string, error) {
	cat, catData, err := r.FetchCatalog(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]CatalogEntry{}
	for _, e := range cat.Scenarios {
		byName[e.Name] = e
	}
	var selected []CatalogEntry
	if len(names) == 0 {
		selected = cat.Scenarios
	} else {
		var unknown []string
		for _, n := range names {
			e, ok := byName[n]
			if !ok {
				unknown = append(unknown, n)
				continue
			}
			selected = append(selected, e)
		}
		if len(unknown) > 0 {
			return nil, fmt.Errorf("unknown scenario(s): %s (available: %s)", strings.Join(unknown, ", "), strings.Join(catNames(cat), ", "))
		}
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(targetDir, "catalog.yaml"), catData, 0o644); err != nil {
		return nil, err
	}
	var pulled []string
	for _, e := range selected {
		if !safeName(e.Name) || strings.Contains(e.Path, "..") {
			return nil, fmt.Errorf("catalog entry %q has unsafe name/path", e.Name)
		}
		finalDir := filepath.Join(targetDir, e.Name)
		if _, err := os.Stat(filepath.Join(finalDir, "scenario.yaml")); err == nil && !force {
			return pulled, fmt.Errorf("scenario %q already exists at %s (use --force to overwrite)", e.Name, finalDir)
		}
		tmpDir, err := os.MkdirTemp(targetDir, ".pull-"+e.Name+"-*")
		if err != nil {
			return pulled, err
		}
		cleanup := func() { _ = os.RemoveAll(tmpDir) }
		remoteDir := path.Dir(e.Path)
		if remoteDir == "." {
			remoteDir = "scenarios/" + e.Name
		}
		files := []string{"scenario.yaml", "criteria-default.yaml", "README.md", "README.zh-CN.md"}
		for i, f := range files {
			data, ferr := r.Fetch(ctx, path.Join(remoteDir, f))
			if ferr != nil {
				if i == 0 {
					cleanup()
					return pulled, fmt.Errorf("scenario %s: %s: %w", e.Name, f, ferr)
				}
				continue // criteria / README files are optional
			}
			if werr := os.WriteFile(filepath.Join(tmpDir, f), data, 0o644); werr != nil {
				cleanup()
				return pulled, werr
			}
		}
		// Validate before committing.
		sc, lerr := Load(filepath.Join(tmpDir, "scenario.yaml"))
		if lerr != nil {
			cleanup()
			return pulled, fmt.Errorf("scenario %s: downloaded scenario is invalid: %w", e.Name, lerr)
		}
		if sc.Metadata.Name != e.Name {
			cleanup()
			return pulled, fmt.Errorf("scenario %s: downloaded metadata.name is %q", e.Name, sc.Metadata.Name)
		}
		_ = os.RemoveAll(finalDir)
		if err := os.Rename(tmpDir, finalDir); err != nil {
			cleanup()
			return pulled, err
		}
		pulled = append(pulled, e.Name)
	}
	return pulled, nil
}

func catNames(c *Catalog) []string {
	out := make([]string, 0, len(c.Scenarios))
	for _, s := range c.Scenarios {
		out = append(out, s.Name)
	}
	return out
}
