// Package scenario loads scenario definitions, default criteria and the remote
// scenario repository (docs/architecture/architecture.md §4.3, cli-reference §8).
package scenario

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/taylor840326/server-node-checker/pkg/version"
)

// Scenario is a parsed scenario.yaml document.
type Scenario struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       Spec     `yaml:"spec" json:"spec"`
	// Path and Dir are derived, not part of the YAML document.
	Path string `yaml:"-" json:"path,omitempty"`
	Dir  string `yaml:"-" json:"dir,omitempty"`
}

// Metadata is scenario identity and compatibility info.
type Metadata struct {
	Name          string `yaml:"name" json:"name"`
	Version       string `yaml:"version" json:"version"`
	Description   string `yaml:"description" json:"description"`
	MinSncVersion string `yaml:"minSncVersion,omitempty" json:"minSncVersion,omitempty"`
}

// ProfileDef is one profile in spec.profiles.
type ProfileDef struct {
	DefaultDuration string `yaml:"defaultDuration" json:"defaultDuration"`
}

// CheckProfileDef is a per-check per-profile duration.
type CheckProfileDef struct {
	Duration string `yaml:"duration,omitempty" json:"duration,omitempty"`
}

// CheckSpec is one entry in spec.checks.
type CheckSpec struct {
	Name     string                     `yaml:"name" json:"name"`
	Plugin   string                     `yaml:"plugin" json:"plugin"`
	Enabled  *bool                      `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Profiles map[string]CheckProfileDef `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	Options  map[string]any             `yaml:"options,omitempty" json:"options,omitempty"`
}

// IsEnabled reports whether the check is enabled (default true).
func (c CheckSpec) IsEnabled() bool { return c.Enabled == nil || *c.Enabled }

// Spec is the scenario body.
type Spec struct {
	DefaultProfile string                `yaml:"defaultProfile" json:"defaultProfile"`
	Profiles       map[string]ProfileDef `yaml:"profiles" json:"profiles"`
	Checks         []CheckSpec           `yaml:"checks" json:"checks"`
}

// CriteriaPath returns the scenario's default criteria file if it exists.
func (s *Scenario) CriteriaPath() string {
	if s.Dir == "" {
		return ""
	}
	p := filepath.Join(s.Dir, "criteria-default.yaml")
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}

// Load parses and validates a scenario file.
func Load(path string) (*Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read scenario %s: %w", path, err)
	}
	return Parse(data, path)
}

// Parse parses and validates scenario YAML (strict: unknown fields rejected).
func Parse(data []byte, path string) (*Scenario, error) {
	var sc Scenario
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&sc); err != nil {
		return nil, fmt.Errorf("scenario %s: %w", path, err)
	}
	abs, _ := filepath.Abs(path)
	sc.Path = abs
	sc.Dir = filepath.Dir(abs)
	if err := sc.Validate(); err != nil {
		return nil, fmt.Errorf("scenario %s: %w", path, err)
	}
	return &sc, nil
}

// Validate checks the scenario document invariants.
func (s *Scenario) Validate() error {
	if s.APIVersion != "snc/v1" {
		return fmt.Errorf("unsupported apiVersion %q (want snc/v1)", s.APIVersion)
	}
	if s.Kind != "Scenario" {
		return fmt.Errorf("unexpected kind %q (want Scenario)", s.Kind)
	}
	if s.Metadata.Name == "" {
		return fmt.Errorf("metadata.name is required")
	}
	if s.Metadata.Version == "" {
		return fmt.Errorf("metadata.version is required")
	}
	if len(s.Spec.Profiles) == 0 {
		return fmt.Errorf("spec.profiles is empty")
	}
	if s.Spec.DefaultProfile == "" {
		return fmt.Errorf("spec.defaultProfile is required")
	}
	if _, ok := s.Spec.Profiles[s.Spec.DefaultProfile]; !ok {
		return fmt.Errorf("spec.defaultProfile %q is not defined in spec.profiles", s.Spec.DefaultProfile)
	}
	for name, p := range s.Spec.Profiles {
		if p.DefaultDuration == "" {
			return fmt.Errorf("spec.profiles.%s.defaultDuration is required", name)
		}
		d, err := ParseDuration(p.DefaultDuration)
		if err != nil {
			return fmt.Errorf("spec.profiles.%s.defaultDuration: %w", name, err)
		}
		if err := ValidateDuration(d); err != nil {
			return fmt.Errorf("spec.profiles.%s.defaultDuration: %w", name, err)
		}
	}
	if len(s.Spec.Checks) == 0 {
		return fmt.Errorf("spec.checks is empty")
	}
	seen := map[string]bool{}
	for i, c := range s.Spec.Checks {
		if c.Name == "" {
			return fmt.Errorf("spec.checks[%d]: name is required", i)
		}
		if seen[c.Name] {
			return fmt.Errorf("spec.checks[%d]: duplicate check name %q", i, c.Name)
		}
		seen[c.Name] = true
		if c.Plugin == "" {
			return fmt.Errorf("spec.checks[%d] (%s): plugin is required", i, c.Name)
		}
		for prof, cp := range c.Profiles {
			if _, ok := s.Spec.Profiles[prof]; !ok {
				return fmt.Errorf("spec.checks[%d] (%s): profile %q is not defined in spec.profiles", i, c.Name, prof)
			}
			if cp.Duration == "" {
				continue
			}
			d, err := ParseDuration(cp.Duration)
			if err != nil {
				return fmt.Errorf("spec.checks[%d] (%s): profiles.%s.duration: %w", i, c.Name, prof, err)
			}
			if err := ValidateDuration(d); err != nil {
				return fmt.Errorf("spec.checks[%d] (%s): profiles.%s.duration: %w", i, c.Name, prof, err)
			}
		}
	}
	if s.Metadata.MinSncVersion != "" {
		if err := CheckMinVersion(s.Metadata.MinSncVersion, version.Version); err != nil {
			return err
		}
	}
	return nil
}

// CheckMinVersion returns an error when required is newer than current.
func CheckMinVersion(required, current string) error {
	req := parseSemver(required)
	cur := parseSemver(current)
	if req == nil {
		return fmt.Errorf("invalid minSncVersion %q", required)
	}
	if cur == nil {
		// dev builds sort as their numeric prefix (v0.1.0-dev => 0.1.0)
		cur = []int{0, 0, 0}
	}
	if compareSemver(req, cur) > 0 {
		return fmt.Errorf("scenario requires snc >= %s, current binary is %s (upgrade snc)", required, current)
	}
	return nil
}

func parseSemver(s string) []int {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return nil
	}
	out := make([]int, 3)
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

func compareSemver(a, b []int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

// EnabledChecks returns enabled checks in declaration order.
func (s *Scenario) EnabledChecks() []CheckSpec {
	var out []CheckSpec
	for _, c := range s.Spec.Checks {
		if c.IsEnabled() {
			out = append(out, c)
		}
	}
	return out
}

// ResolveDuration returns the effective duration for a check under a profile:
// scenario profile default, overridden by the check's per-profile duration.
func (s *Scenario) ResolveDuration(c CheckSpec, profile string) (time.Duration, error) {
	pd, ok := s.Spec.Profiles[profile]
	if !ok {
		return 0, fmt.Errorf("unknown profile %q (available: %s)", profile, strings.Join(s.ProfileNames(), ", "))
	}
	raw := pd.DefaultDuration
	if cp, ok := c.Profiles[profile]; ok && cp.Duration != "" {
		raw = cp.Duration
	}
	return ParseDuration(raw)
}

// ProfileNames returns profile names sorted (fast, durable, ...).
func (s *Scenario) ProfileNames() []string {
	out := make([]string, 0, len(s.Spec.Profiles))
	for n := range s.Spec.Profiles {
		out = append(out, n)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
