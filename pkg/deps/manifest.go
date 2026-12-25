// Package deps resolves, probes and installs the external tools declared by
// check plugins (docs/architecture/architecture.md §9).
package deps

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// ToolSpec is one tool entry in a plugin repository's manifest.json.
type ToolSpec struct {
	MinVersion string            `json:"minVersion"`
	Repo       string            `json:"repo,omitempty"`
	ReleaseTag string            `json:"releaseTag,omitempty"`
	Assets     map[string]string `json:"assets,omitempty"`
	Sha256     map[string]string `json:"sha256,omitempty"`
	Apt        string            `json:"apt,omitempty"`
	Dnf        string            `json:"dnf,omitempty"`
	Epel       bool              `json:"epel,omitempty"`

	// Paths are absolute candidate locations to probe before PATH lookup.
	// Empty means only the tool name is looked up on PATH.
	Paths []string `json:"paths,omitempty"`
	// VersionArgs overrides the arguments passed to the tool for probing
	// (default ["--version"]).
	VersionArgs []string `json:"versionArgs,omitempty"`
	// VersionPattern is an optional regular expression applied to the probe
	// output; capture group 1 (or the whole match) is the version string.
	VersionPattern string `json:"versionPattern,omitempty"`
}

// Manifest is the parsed tools manifest of one plugin repository.
type Manifest struct {
	SchemaVersion string              `json:"schemaVersion"`
	Tools         map[string]ToolSpec `json:"tools"`
}

// ParseManifest parses and validates a manifest.json document.
func ParseManifest(data []byte) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("parse tools manifest: %w", err)
	}
	if m.SchemaVersion != "1" {
		return nil, fmt.Errorf("tools manifest: unsupported schemaVersion %q (want \"1\")", m.SchemaVersion)
	}
	if len(m.Tools) == 0 {
		return nil, fmt.Errorf("tools manifest: tools is empty")
	}
	for name, spec := range m.Tools {
		if err := validateToolSpec(name, spec); err != nil {
			return nil, err
		}
	}
	return &m, nil
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validateToolSpec(name string, s ToolSpec) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("tools manifest: tool name is empty")
	}
	if len(s.Paths) > 0 {
		for _, p := range s.Paths {
			if !path.IsAbs(p) {
				return fmt.Errorf("tools manifest: tool %q path %q must be absolute", name, p)
			}
		}
	}
	for _, a := range s.VersionArgs {
		if a == "" {
			return fmt.Errorf("tools manifest: tool %q versionArgs contains an empty argument", name)
		}
	}
	if s.VersionPattern != "" {
		if _, err := regexp.Compile(s.VersionPattern); err != nil {
			return fmt.Errorf("tools manifest: tool %q versionPattern: %w", name, err)
		}
	}
	if len(s.Assets) > 0 || len(s.Sha256) > 0 {
		if s.Repo == "" || !strings.Contains(s.Repo, "/") {
			return fmt.Errorf("tools manifest: tool %q assets require repo (owner/repo)", name)
		}
		if s.ReleaseTag == "" {
			return fmt.Errorf("tools manifest: tool %q assets require releaseTag", name)
		}
		if len(s.Assets) != len(s.Sha256) {
			return fmt.Errorf("tools manifest: tool %q assets and sha256 platforms differ", name)
		}
		for platform, file := range s.Assets {
			if file == "" || strings.ContainsAny(file, `/\`) {
				return fmt.Errorf("tools manifest: tool %q asset for %s has invalid file %q", name, platform, file)
			}
			sum := s.Sha256[platform]
			if !sha256Re.MatchString(sum) {
				return fmt.Errorf("tools manifest: tool %q %s sha256 is not 64 lowercase hex", name, platform)
			}
		}
	}
	return nil
}

// ToolSource is a tool definition resolved from a plugin repository manifest.
type ToolSource struct {
	// Repo is the plugin repository name that supplied the tool definition.
	Repo string
	// TokenEnv is the optional environment variable holding the GitHub token
	// for the repository (empty means GITHUB_TOKEN).
	TokenEnv string
	Spec     ToolSpec
}

// ToolResolver resolves a tool required by a plugin from the manifests of
// registered plugin repositories.
type ToolResolver interface {
	LookupTool(pluginName, toolName string) (ToolSource, bool)
}

// Tool is one merged external tool requirement plus its resolved manifest
// specification (zero Spec when no plugin repository defines the tool).
type Tool struct {
	Name        string
	Requirement plugin.Requirement
	Spec        ToolSpec
	PluginRepo  string
	TokenEnv    string
}

// AssetURL returns the GitHub release download URL for a tool/platform, or ""
// when the resolved manifest has no pinned asset for it.
func (t Tool) AssetURL(platform string) string {
	if t.Spec.Repo == "" || t.Spec.ReleaseTag == "" {
		return ""
	}
	if t.Spec.Sha256[platform] == "" || t.Spec.Assets[platform] == "" {
		return ""
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", t.Spec.Repo, t.Spec.ReleaseTag, t.Spec.Assets[platform])
}

// SHA256 returns the pinned checksum for tool/platform, or "".
func (t Tool) SHA256(platform string) string {
	return t.Spec.Sha256[platform]
}

// Collect merges requirements from plugin descriptors: same tool name keeps
// the highest minVersion and the union of platforms/package names.
func Collect(descs []plugin.Descriptor) []plugin.Requirement {
	tools, _ := CollectTools(descs, nil)
	out := make([]plugin.Requirement, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Requirement)
	}
	return out
}

// CollectTools merges requirements from plugin descriptors and resolves each
// tool's manifest specification from resolver (when non-nil). Conflicting
// definitions of the same tool in two plugin repositories are an error.
func CollectTools(descs []plugin.Descriptor, resolver ToolResolver) ([]Tool, error) {
	type merged struct {
		req       plugin.Requirement
		providers []string
	}
	byName := map[string]*merged{}
	var order []string
	seenProvider := map[string]map[string]bool{}
	for _, d := range descs {
		for _, r := range d.Requirements {
			cur, ok := byName[r.Name]
			if !ok {
				cp := r
				cur = &merged{req: cp}
				byName[r.Name] = cur
				order = append(order, r.Name)
				seenProvider[r.Name] = map[string]bool{}
			} else {
				if VersionCompare(r.MinVersion, cur.req.MinVersion) > 0 {
					cur.req.MinVersion = r.MinVersion
				}
				cur.req.Platforms = union(cur.req.Platforms, r.Platforms)
				if cur.req.Apt == "" {
					cur.req.Apt = r.Apt
				}
				if cur.req.Dnf == "" {
					cur.req.Dnf = r.Dnf
				}
			}
			if d.Name != "" && !seenProvider[r.Name][d.Name] {
				seenProvider[r.Name][d.Name] = true
				cur.providers = append(cur.providers, d.Name)
			}
		}
	}
	out := make([]Tool, 0, len(order))
	for _, n := range order {
		m := byName[n]
		t := Tool{Name: n, Requirement: m.req}
		if resolver != nil {
			var (
				have     bool
				prevRepo string
				prev     ToolSource
			)
			for _, pn := range m.providers {
				src, ok := resolver.LookupTool(pn, n)
				if !ok {
					continue
				}
				if have {
					if prevRepo != src.Repo || prev.TokenEnv != src.TokenEnv || !reflect.DeepEqual(prev.Spec, src.Spec) {
						return nil, fmt.Errorf("tool %q has conflicting definitions in plugin repositories %q and %q", n, prevRepo, src.Repo)
					}
					continue
				}
				have = true
				prevRepo = src.Repo
				prev = src
			}
			if have {
				t.Spec = prev.Spec
				t.PluginRepo = prev.Repo
				t.TokenEnv = prev.TokenEnv
				if t.Requirement.Apt == "" {
					t.Requirement.Apt = t.Spec.Apt
				}
				if t.Requirement.Dnf == "" {
					t.Requirement.Dnf = t.Spec.Dnf
				}
			}
		}
		out = append(out, t)
	}
	return out, nil
}

func union(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// VersionCompare compares dotted numeric versions; missing parts are 0.
// Returns -1, 0 or 1. Non-numeric suffixes are ignored.
func VersionCompare(a, b string) int {
	pa := splitVersion(a)
	pb := splitVersion(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func splitVersion(v string) []int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n := 0
		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}

// PlatformSupported reports whether platform is listed (empty list = all).
func PlatformSupported(req plugin.Requirement, platform string) bool {
	if len(req.Platforms) == 0 {
		return true
	}
	for _, p := range req.Platforms {
		if p == platform {
			return true
		}
	}
	return false
}
