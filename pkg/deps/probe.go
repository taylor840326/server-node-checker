package deps

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

// Tool status values (cli-reference §4.4).
const (
	StatusOK                  = "ok"
	StatusMissing             = "missing"
	StatusOld                 = "old"
	StatusUnsupportedPlatform = "unsupported_platform"
)

// ToolResult is the probe outcome for one tool on one node.
type ToolResult struct {
	Name     string `json:"name"`
	Required string `json:"required"`
	Found    string `json:"found,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
}

// Probe detects the node platform and probes one tool.
func Probe(ctx context.Context, exec node.Executor, req plugin.Requirement, platform string) ToolResult {
	res := ToolResult{Name: req.Name, Required: req.MinVersion}
	if platform == "" {
		platform = DetectPlatform(ctx, exec)
	}
	res.Detail = platform
	if !PlatformSupported(req, platform) {
		res.Status = StatusUnsupportedPlatform
		return res
	}
	found, ver, err := toolVersion(ctx, exec, req.Name)
	if err != nil {
		res.Status = "error"
		res.Detail = err.Error()
		return res
	}
	if !found {
		res.Status = StatusMissing
		return res
	}
	res.Found = ver
	if req.MinVersion != "" && ver != "" && VersionCompare(ver, req.MinVersion) < 0 {
		res.Status = StatusOld
		return res
	}
	res.Status = StatusOK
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

func toolVersion(ctx context.Context, exec node.Executor, tool string) (found bool, version string, err error) {
	res, err := exec.Run(ctx, []string{tool, "--version"}, node.RunOptions{Timeout: 15e9})
	if err != nil {
		return false, "", err
	}
	combined := res.Stdout + "\n" + res.Stderr
	if res.ExitCode == 127 || strings.Contains(strings.ToLower(combined), "command not found") || strings.Contains(strings.ToLower(combined), "not found") {
		return false, "", nil
	}
	if res.ExitCode != 0 && combined == "" {
		return false, "", nil
	}
	m := versionRe.FindStringSubmatch(combined)
	if len(m) == 2 {
		return true, m[1], nil
	}
	// Fallback: first dotted number in output.
	m2 := regexp.MustCompile(`([0-9]+\.[0-9]+(?:\.[0-9]+)?)`).FindStringSubmatch(combined)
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
