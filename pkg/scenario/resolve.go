package scenario

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ConfigDir returns the default local scenario directory
// ($XDG_CONFIG_HOME/snc/scenarios or ~/.config/snc/scenarios).
func ConfigDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "snc", "scenarios")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "snc", "scenarios")
}

// SearchDirs returns scenario search directories in resolution order
// (cli-reference §8.2): flag dir, SNC_SCENARIO_DIR, ./scenarios, config dir.
func SearchDirs(dirFlag string) []string {
	var dirs []string
	add := func(d string) {
		if d == "" {
			return
		}
		abs, err := filepath.Abs(d)
		if err == nil {
			d = abs
		}
		for _, e := range dirs {
			if e == d {
				return
			}
		}
		dirs = append(dirs, d)
	}
	add(dirFlag)
	add(os.Getenv("SNC_SCENARIO_DIR"))
	add("scenarios")
	add(ConfigDir())
	return dirs
}

// IsPathLike reports whether arg should be treated as a scenario file path.
func IsPathLike(arg string) bool {
	return strings.Contains(arg, "/") || strings.HasSuffix(arg, ".yaml") || strings.HasSuffix(arg, ".yml")
}

// Resolve locates a scenario by name or file path. It returns the resolved
// file path and the list of searched candidate paths (for error messages).
func Resolve(arg, dirFlag string) (string, []string, error) {
	if arg == "" {
		return "", nil, fmt.Errorf("scenario name is required (--scenario)")
	}
	if IsPathLike(arg) {
		expanded := expandUser(arg)
		if st, err := os.Stat(expanded); err == nil && !st.IsDir() {
			abs, _ := filepath.Abs(expanded)
			return abs, []string{abs}, nil
		}
		return "", []string{expanded}, fmt.Errorf("scenario file not found: %s", expanded)
	}
	var searched []string
	for _, dir := range SearchDirs(dirFlag) {
		cands := []string{
			filepath.Join(dir, arg, "scenario.yaml"),
			filepath.Join(dir, arg+".yaml"),
		}
		for _, c := range cands {
			searched = append(searched, c)
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, searched, nil
			}
		}
	}
	return "", searched, fmt.Errorf("scenario %q not found; searched:\n  %s\nrun `snc scenarios pull %s` or pass --scenario-dir <dir>", arg, strings.Join(searched, "\n  "), arg)
}

func expandUser(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// LocalEntry describes a scenario found on disk.
type LocalEntry struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Source      string `json:"source"`
	Shadowed    bool   `json:"shadowed,omitempty"`
}

// ListLocal scans the search directories for scenarios (name/*.yaml or
// <name>.yaml), first match wins, later duplicates marked shadowed.
func ListLocal(dirFlag string) ([]LocalEntry, error) {
	var out []LocalEntry
	seen := map[string]bool{}
	for _, dir := range SearchDirs(dirFlag) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		var found []LocalEntry
		for _, ent := range ents {
			var p string
			if ent.IsDir() {
				p = filepath.Join(dir, ent.Name(), "scenario.yaml")
			} else if strings.HasSuffix(ent.Name(), ".yaml") || strings.HasSuffix(ent.Name(), ".yml") {
				p = filepath.Join(dir, ent.Name())
			} else {
				continue
			}
			if st, err := os.Stat(p); err != nil || st.IsDir() {
				continue
			}
			sc, err := Load(p)
			if err != nil {
				continue
			}
			found = append(found, LocalEntry{
				Name: sc.Metadata.Name, Version: sc.Metadata.Version, Description: sc.Metadata.Description,
				Path: p, Source: "local",
			})
		}
		sort.Slice(found, func(i, j int) bool { return found[i].Name < found[j].Name })
		for _, e := range found {
			if seen[e.Name] {
				e.Shadowed = true
			} else {
				seen[e.Name] = true
			}
			out = append(out, e)
		}
	}
	return out, nil
}
