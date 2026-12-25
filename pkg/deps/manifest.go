// Package deps resolves, probes and installs the external tools declared by
// check plugins (docs/architecture/architecture.md §9).
package deps

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/tools"
)

// ToolSpec is one tool entry in manifest.json.
type ToolSpec struct {
	MinVersion string            `json:"minVersion"`
	Repo       string            `json:"repo"`
	ReleaseTag string            `json:"releaseTag"`
	Assets     map[string]string `json:"assets"`
	Sha256     map[string]string `json:"sha256"`
	Apt        string            `json:"apt"`
	Dnf        string            `json:"dnf"`
	Epel       bool              `json:"epel"`
}

// Manifest is the parsed tools manifest.
type Manifest struct {
	SchemaVersion string              `json:"schemaVersion"`
	Tools         map[string]ToolSpec `json:"tools"`
}

// LoadManifest parses the embedded manifest.
func LoadManifest() (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(tools.ManifestJSON, &m); err != nil {
		return nil, fmt.Errorf("embedded tools manifest: %w", err)
	}
	return &m, nil
}

// Lookup returns the manifest entry for a tool name.
func Lookup(name string) (ToolSpec, bool) {
	m, err := LoadManifest()
	if err != nil {
		return ToolSpec{}, false
	}
	s, ok := m.Tools[name]
	return s, ok
}

// AssetURL returns the GitHub release download URL for a tool/platform, or ""
// when the manifest has no asset for it.
func AssetURL(name, platform string) string {
	s, ok := Lookup(name)
	if !ok {
		return ""
	}
	if s.Sha256[platform] == "" {
		return "" // only install assets whose checksum is pinned
	}
	asset := s.Assets[platform]
	if asset == "" {
		return ""
	}
	repo := s.Repo
	if repo == "" {
		repo = "taylor840326/server-node-checker"
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, s.ReleaseTag, asset)
}

// Sha256For returns the pinned checksum for tool/platform.
func Sha256For(name, platform string) string {
	s, ok := Lookup(name)
	if !ok {
		return ""
	}
	return s.Sha256[platform]
}

// Collect merges requirements from plugin descriptors: same tool name keeps
// the highest minVersion and the union of platforms/package names.
func Collect(descs []plugin.Descriptor) []plugin.Requirement {
	byName := map[string]*plugin.Requirement{}
	var order []string
	for _, d := range descs {
		for _, r := range d.Requirements {
			cur, ok := byName[r.Name]
			if !ok {
				cp := r
				cur = &cp
				byName[r.Name] = cur
				order = append(order, r.Name)
				continue
			}
			if VersionCompare(r.MinVersion, cur.MinVersion) > 0 {
				cur.MinVersion = r.MinVersion
			}
			cur.Platforms = union(cur.Platforms, r.Platforms)
			if cur.Apt == "" {
				cur.Apt = r.Apt
			}
			if cur.Dnf == "" {
				cur.Dnf = r.Dnf
			}
		}
	}
	out := make([]plugin.Requirement, 0, len(order))
	for _, n := range order {
		out = append(out, *byName[n])
	}
	return out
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
