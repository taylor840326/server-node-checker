package deps

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/node"
)

// Tool status values (cli-reference §4.4).
const (
	StatusOK                  = "ok"
	StatusMissing             = "missing"
	StatusOld                 = "old"
	StatusUnknown             = "unknown"
	StatusUnsupportedPlatform = "unsupported_platform"
)

// ToolResult is the probe outcome for one tool on one node.
type ToolResult struct {
	Name     string `json:"name"`
	Required string `json:"required"`
	Found    string `json:"found,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Path     string `json:"path,omitempty"`
}

// Probe detects the node platform and probes one tool.
func Probe(ctx context.Context, exec node.Executor, tool Tool, platform string) ToolResult {
	req := tool.Requirement
	res := ToolResult{Name: req.Name, Required: req.MinVersion}
	if platform == "" {
		platform = DetectPlatform(ctx, exec)
	}
	if !PlatformSupported(req, platform) {
		res.Status = StatusUnsupportedPlatform
		res.Detail = platform
		return res
	}
	candidates := make([]string, 0, len(tool.Spec.Paths)+1)
	for _, p := range tool.Spec.Paths {
		if p != "" {
			candidates = append(candidates, p)
		}
	}
	candidates = append(candidates, req.Name)
	var lastErr error
	for _, cand := range candidates {
		found, ver, err := toolVersion(ctx, exec, cand, tool.Spec.VersionArgs, tool.Spec.VersionPattern)
		if err != nil {
			// A configured candidate that cannot be executed (for example an
			// absolute install-dir path that does not exist yet) must not hide
			// a working binary found through a later candidate such as PATH.
			lastErr = err
			continue
		}
		lastErr = nil
		if !found {
			continue
		}
		res.Found = ver
		res.Path = cand
		if ver == "" || ver == "unknown" {
			res.Status = StatusUnknown
			if cand != req.Name {
				res.Detail = "found at " + cand
			}
			return res
		}
		if req.MinVersion != "" && VersionCompare(ver, req.MinVersion) < 0 {
			res.Status = StatusOld
			if cand != req.Name {
				res.Detail = "found at " + cand
			}
			return res
		}
		res.Status = StatusOK
		if cand != req.Name {
			res.Detail = "found at " + cand
		}
		return res
	}
	if lastErr != nil {
		res.Status = "error"
		res.Detail = lastErr.Error()
		return res
	}
	res.Status = StatusMissing
	return res
}

// DetectPlatform runs uname -s / -m on the node and maps to Go's GOOS/GOARCH.
func DetectPlatform(ctx context.Context, exec node.Executor) string {
	osRes, err := exec.Run(ctx, []string{"uname", "-s"}, node.RunOptions{Timeout: 10e9})
	if err != nil || osRes.ExitCode != 0 {
		return "unknown"
	}
	arRes, err := exec.Run(ctx, []string{"uname", "-m"}, node.RunOptions{Timeout: 10e9})
	if err != nil || arRes.ExitCode != 0 {
		return "unknown"
	}
	goos := strings.ToLower(strings.TrimSpace(osRes.Stdout))
	arch := strings.TrimSpace(arRes.Stdout)
	switch arch {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	case "armv7l":
		arch = "arm"
	}
	return goos + "/" + arch
}

var versionRe = regexp.MustCompile(`(?i)version\s+v?([0-9]+(?:\.[0-9]+)+)`)
var dottedRe = regexp.MustCompile(`([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)

func toolVersion(ctx context.Context, exec node.Executor, tool string, versionArgs []string, versionPattern string) (found bool, version string, err error) {
	args := versionArgs
	if len(args) == 0 {
		args = []string{"--version"}
	}
	argv := append([]string{tool}, args...)
	res, err := exec.Run(ctx, argv, node.RunOptions{Timeout: 15e9})
	if err != nil {
		return false, "", err
	}
	combined := res.Stdout + "\n" + res.Stderr
	lower := strings.ToLower(combined)
	if res.ExitCode == 127 || strings.Contains(lower, "command not found") || strings.Contains(lower, "not found") || strings.Contains(lower, "no such file or directory") {
		return false, "", nil
	}
	if res.ExitCode != 0 && combined == "" {
		return false, "", nil
	}
	if versionPattern != "" {
		re, cerr := regexp.Compile(versionPattern)
		if cerr != nil {
			return false, "", fmt.Errorf("invalid versionPattern for %s: %w", tool, cerr)
		}
		m := re.FindStringSubmatch(combined)
		if len(m) == 0 {
			if res.ExitCode == 0 {
				return true, "unknown", nil
			}
			return false, "", nil
		}
		if len(m) > 1 && m[1] != "" {
			return true, strings.TrimSpace(m[1]), nil
		}
		return true, strings.TrimSpace(m[0]), nil
	}
	m := versionRe.FindStringSubmatch(combined)
	if len(m) == 2 {
		return true, m[1], nil
	}
	// Fallback: first dotted number in output.
	m2 := dottedRe.FindStringSubmatch(combined)
	if len(m2) == 2 {
		return true, m2[1], nil
	}
	if res.ExitCode == 0 {
		return true, "unknown", nil
	}
	return false, "", nil
}

// EffectivePlatformTitle is a small helper for logs.
func EffectivePlatformTitle(nodeName, platform string) string {
	return fmt.Sprintf("%s (%s)", nodeName, platform)
}
