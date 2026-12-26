package pluginrepo

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/version"
)

// Catalog is a plugin repository's catalog.yaml document.
type Catalog struct {
	APIVersion      string        `yaml:"apiVersion" json:"apiVersion"`
	Kind            string        `yaml:"kind" json:"kind"`
	ProtocolVersion int           `yaml:"protocolVersion" json:"protocolVersion"`
	MinSncVersion   string        `yaml:"minSncVersion,omitempty" json:"minSncVersion,omitempty"`
	ReleaseTag      string        `yaml:"releaseTag,omitempty" json:"releaseTag,omitempty"`
	Plugins         []PluginEntry `yaml:"plugins" json:"plugins"`
}

// Asset describes one platform-specific plugin binary.
type Asset struct {
	File   string `yaml:"file" json:"file"`
	URL    string `yaml:"url,omitempty" json:"url,omitempty"`
	SHA256 string `yaml:"sha256" json:"sha256"`
}

// PluginEntry is the metadata of one plugin in a catalog.
type PluginEntry struct {
	Name            string                        `yaml:"name" json:"name"`
	Category        string                        `yaml:"category,omitempty" json:"category,omitempty"`
	Version         string                        `yaml:"version" json:"version"`
	Description     string                        `yaml:"description" json:"description"`
	Checks          []string                      `yaml:"checks" json:"checks"`
	Order           int                           `yaml:"order,omitempty" json:"order,omitempty"`
	Pairwise        bool                          `yaml:"pairwise,omitempty" json:"pairwise,omitempty"`
	Defaults        map[string]plugin.ProfileSpec `yaml:"defaults,omitempty" json:"defaults,omitempty"`
	Requirements    []plugin.Requirement          `yaml:"requirements,omitempty" json:"requirements,omitempty"`
	Platforms       []string                      `yaml:"platforms" json:"platforms"`
	Assets          map[string]Asset              `yaml:"assets" json:"assets"`
	DefaultCriteria *criteria.Criteria            `yaml:"defaultCriteria,omitempty" json:"defaultCriteria,omitempty"`
}

var sha256Rx = regexp.MustCompile(`^[0-9a-f]{64}$`)
var pluginNameRx = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// RequiredPlatforms are the minimum node architectures a plugin repository
// must publish binaries for.
var RequiredPlatforms = []string{"linux/amd64", "linux/arm64"}

// ParseCatalog parses and validates a catalog.yaml document.
func ParseCatalog(data []byte) (*Catalog, error) {
	var c Catalog
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse plugin catalog: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks the catalog contract.
func (c *Catalog) Validate() error {
	if c.APIVersion != "snc/v1" {
		return fmt.Errorf("plugin catalog: apiVersion = %q, want snc/v1", c.APIVersion)
	}
	if c.Kind != "PluginCatalog" {
		return fmt.Errorf("plugin catalog: kind = %q, want PluginCatalog", c.Kind)
	}
	if c.ProtocolVersion != plugin.ProtocolVersion {
		return fmt.Errorf("plugin catalog: protocolVersion %d is not supported (snc supports %d; upgrade snc or use a compatible plugin repository)", c.ProtocolVersion, plugin.ProtocolVersion)
	}
	if c.MinSncVersion != "" {
		if err := scenario.CheckMinVersion(c.MinSncVersion, version.Version); err != nil {
			return fmt.Errorf("plugin catalog: %w", err)
		}
	}
	if len(c.Plugins) == 0 {
		return fmt.Errorf("plugin catalog: no plugins declared")
	}
	seen := map[string]bool{}
	for i := range c.Plugins {
		p := &c.Plugins[i]
		if !pluginNameRx.MatchString(p.Name) {
			return fmt.Errorf("plugin catalog: invalid plugin name %q", p.Name)
		}
		if seen[p.Name] {
			return fmt.Errorf("plugin catalog: duplicate plugin %q", p.Name)
		}
		seen[p.Name] = true
		if strings.TrimSpace(p.Version) == "" {
			return fmt.Errorf("plugin %q: missing version", p.Name)
		}
		if len(p.Checks) == 0 {
			return fmt.Errorf("plugin %q: checks is empty", p.Name)
		}
		for _, rp := range RequiredPlatforms {
			has := false
			for _, pl := range p.Platforms {
				if pl == rp {
					has = true
					break
				}
			}
			if !has {
				return fmt.Errorf("plugin %q: platforms must include %s", p.Name, rp)
			}
			a, ok := p.Assets[rp]
			if !ok {
				return fmt.Errorf("plugin %q: missing asset for %s", p.Name, rp)
			}
			if a.File == "" {
				return fmt.Errorf("plugin %q: asset %s has empty file", p.Name, rp)
			}
			if !sha256Rx.MatchString(a.SHA256) {
				return fmt.Errorf("plugin %q: asset %s sha256 must be 64 lowercase hex characters (got %q)", p.Name, rp, a.SHA256)
			}
			if strings.ContainsAny(a.File, `/\`) {
				return fmt.Errorf("plugin %q: asset %s file must be a plain filename, got %q", p.Name, rp, a.File)
			}
		}
		if len(p.Platforms) != len(p.Assets) {
			return fmt.Errorf("plugin %q: platforms and assets must list the same platforms", p.Name)
		}
		for _, pl := range p.Platforms {
			a, ok := p.Assets[pl]
			if !ok || a.File == "" || !sha256Rx.MatchString(a.SHA256) {
				return fmt.Errorf("plugin %q: invalid or missing asset for %s", p.Name, pl)
			}
		}
		if p.DefaultCriteria != nil {
			if p.DefaultCriteria.APIVersion == "" {
				p.DefaultCriteria.APIVersion = "snc/v1"
			}
			if p.DefaultCriteria.Kind == "" {
				p.DefaultCriteria.Kind = "Criteria"
			}
			if err := p.DefaultCriteria.Validate(); err != nil {
				return fmt.Errorf("plugin %q: defaultCriteria: %w", p.Name, err)
			}
		}
	}
	return nil
}
