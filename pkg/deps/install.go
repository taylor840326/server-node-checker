package deps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
)

// Source selects the installation strategy.
const (
	SourceAuto   = "auto"
	SourceGithub = "github"
	SourceApt    = "apt"
	SourceDnf    = "dnf"
)

// InstallOptions controls Install.
type InstallOptions struct {
	Source     string
	InstallDir string
	Force      bool
	DryRun     bool
	Platform   string
	ProxyEnv   map[string]string
	Logf       func(format string, args ...any)
}

func (o *InstallOptions) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// InstallAction describes one planned or executed installation step.
type InstallAction struct {
	Tool    string   `json:"tool"`
	Node    string   `json:"node"`
	Source  string   `json:"source"`
	Command []string `json:"command,omitempty"`
	DryRun  bool     `json:"dryRun,omitempty"`
	Status  string   `json:"status"` // planned | ok | failed | skipped
	Detail  string   `json:"detail,omitempty"`
	// Path is the installed destination for a GitHub asset install.
	Path string `json:"path,omitempty"`
	// ExistedBefore reports whether Path already existed before this install.
	ExistedBefore bool `json:"existedBefore,omitempty"`
}

// WithInstallDir returns a copy of tool whose probe candidates include the
// binary installed under installDir. This lets probes find tools installed
// with a custom --install-dir even when that directory is not on PATH.
func WithInstallDir(tool Tool, installDir string) Tool {
	if installDir == "" {
		return tool
	}
	cand := path.Join(installDir, tool.Name)
	paths := tool.Spec.Paths
	for _, p := range paths {
		if p == cand {
			return tool
		}
	}
	out := tool
	out.Spec.Paths = append([]string{cand}, paths...)
	return out
}

// Install probes and installs one tool on one node according to the source
// order (auto: github -> apt -> dnf), then re-probes.
func Install(ctx context.Context, exec node.Executor, nodeName string, tool Tool, opts InstallOptions) (InstallAction, error) {
	req := tool.Requirement
	act := InstallAction{Tool: req.Name, Node: nodeName, DryRun: opts.DryRun}
	platform := opts.Platform
	if platform == "" {
		platform = DetectPlatform(ctx, exec)
	}
	probe := Probe(ctx, exec, tool, platform)
	if probe.Status == StatusOK && !opts.Force {
		act.Status = "skipped"
		act.Detail = "already satisfied (" + probe.Found + ")"
		if probe.Path != "" && probe.Path != req.Name {
			act.Path = probe.Path
		}
		return act, nil
	}
	if probe.Status == StatusUnknown {
		act.Status = "failed"
		loc := probe.Path
		if loc == "" {
			loc = req.Name
		}
		act.Detail = fmt.Sprintf("version of %s at %s could not be determined; refusing to install", req.Name, loc)
		return act, fmt.Errorf("%s on %s: %s", req.Name, nodeName, act.Detail)
	}
	if !PlatformSupported(req, platform) {
		act.Status = "failed"
		act.Detail = "unsupported platform " + platform
		return act, fmt.Errorf("%s: unsupported platform %s", req.Name, platform)
	}
	src := opts.Source
	if src == "" {
		src = SourceAuto
	}
	var order []string
	switch src {
	case SourceAuto:
		order = []string{SourceGithub, SourceApt, SourceDnf}
	case SourceGithub, SourceApt, SourceDnf:
		order = []string{src}
	default:
		return act, fmt.Errorf("unknown deps source %q (want auto|github|apt|dnf)", src)
	}
	var lastErr error
	for _, s := range order {
		ok, a, err := trySource(ctx, exec, nodeName, tool, s, platform, opts)
		if ok {
			a.Source = s
			if a.Status == "" {
				a.Status = "ok"
			}
			if opts.Force {
				a.Detail = "reinstalled"
			}
			return a, nil
		}
		if err != nil {
			lastErr = err
			opts.logf("deps: %s on %s via %s failed: %v", req.Name, nodeName, s, err)
		}
	}
	if src != SourceAuto {
		act.Status = "failed"
		if lastErr != nil {
			act.Detail = lastErr.Error()
		}
		return act, lastErr
	}
	// Report the final probe state after trying all sources.
	act.Status = "failed"
	if lastErr != nil {
		act.Detail = lastErr.Error()
	} else {
		act.Detail = "all install sources failed"
	}
	return act, fmt.Errorf("%s on %s: %s", req.Name, nodeName, act.Detail)
}

func trySource(ctx context.Context, exec node.Executor, nodeName string, tool Tool, source, platform string, opts InstallOptions) (bool, InstallAction, error) {
	req := tool.Requirement
	act := InstallAction{Tool: req.Name, Node: nodeName, Source: source, DryRun: opts.DryRun}
	installDir := opts.InstallDir
	if installDir == "" {
		installDir = "/usr/local/bin"
	}
	switch source {
	case SourceGithub:
		url := tool.AssetURL(platform)
		sha := tool.SHA256(platform)
		if url == "" || sha == "" {
			return false, act, fmt.Errorf("no pinned GitHub asset in manifest for %s/%s", req.Name, platform)
		}
		dest := path.Join(installDir, req.Name)
		act.Path = dest
		if res, terr := exec.Run(ctx, []string{"test", "-f", dest}, node.RunOptions{Timeout: 30 * time.Second}); terr == nil && res.ExitCode == 0 {
			act.ExistedBefore = true
		}
		act.Command = []string{"install", "-m", "0755", "<downloaded:" + req.Name + ">", dest}
		if opts.DryRun {
			act.Status = "planned"
			return false, act, nil
		}
		local, err := downloadVerified(ctx, url, sha, tool.TokenEnv)
		if err != nil {
			return false, act, err
		}
		defer os.Remove(local)
		remote := path.Join("/tmp", fmt.Sprintf("snc-deps-%s-%d", req.Name, time.Now().UnixNano()))
		if err := exec.Copy(ctx, local, remote, 0o755); err != nil {
			return false, act, fmt.Errorf("copy asset to node: %w", err)
		}
		defer func() {
			_, _ = exec.Run(context.Background(), []string{"rm", "-f", remote}, node.RunOptions{})
		}()
		if res, err := exec.Run(ctx, []string{"install", "-m", "0755", remote, dest}, node.RunOptions{Sudo: true, Timeout: 2 * time.Minute}); err != nil || res.ExitCode != 0 {
			return false, act, fmt.Errorf("install asset: %w (exit %d) %s", err, res.ExitCode, strings.TrimSpace(res.Stderr))
		}
		return reprobeOK(ctx, exec, tool, platform, dest), act, nil

	case SourceApt:
		pkg := req.Apt
		if pkg == "" {
			pkg = tool.Spec.Apt
		}
		if pkg == "" {
			return false, act, fmt.Errorf("no apt package name for %s", req.Name)
		}
		env := proxyEnv(opts.ProxyEnv)
		env["DEBIAN_FRONTEND"] = "noninteractive"
		act.Command = []string{"apt-get", "install", "-y", pkg}
		if opts.DryRun {
			act.Status = "planned"
			return false, act, nil
		}
		if res, err := exec.Run(ctx, []string{"apt-get", "install", "-y", pkg}, node.RunOptions{Sudo: true, Env: env, Timeout: 10 * time.Minute}); err != nil || res.ExitCode != 0 {
			// One retry after refreshing the package index.
			if res, err2 := exec.Run(ctx, []string{"sh", "-c", "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y " + shellQuote(pkg)}, node.RunOptions{Sudo: true, Env: env, Timeout: 15 * time.Minute}); err2 != nil || res.ExitCode != 0 {
				return false, act, fmt.Errorf("apt install %s failed: %v %s", pkg, err, strings.TrimSpace(res.Stderr))
			}
		}
		if !reprobeOK(ctx, exec, tool, platform, "") {
			return false, act, fmt.Errorf("apt install %s finished but %s is still not satisfied", pkg, req.Name)
		}
		return true, act, nil

	case SourceDnf:
		pkg := req.Dnf
		if pkg == "" {
			pkg = tool.Spec.Dnf
		}
		if pkg == "" {
			return false, act, fmt.Errorf("no dnf package name for %s", req.Name)
		}
		env := proxyEnv(opts.ProxyEnv)
		act.Command = []string{"dnf", "install", "-y", pkg}
		if opts.DryRun {
			act.Status = "planned"
			return false, act, nil
		}
		res, err := exec.Run(ctx, []string{"dnf", "install", "-y", pkg}, node.RunOptions{Sudo: true, Env: env, Timeout: 15 * time.Minute})
		if err != nil || res.ExitCode != 0 {
			if tool.Spec.Epel {
				_, _ = exec.Run(ctx, []string{"dnf", "install", "-y", "epel-release"}, node.RunOptions{Sudo: true, Env: env, Timeout: 10 * time.Minute})
			}
			if res2, err2 := exec.Run(ctx, []string{"dnf", "install", "-y", pkg}, node.RunOptions{Sudo: true, Env: env, Timeout: 15 * time.Minute}); err2 != nil || res2.ExitCode != 0 {
				return false, act, fmt.Errorf("dnf install %s failed: %v %s", pkg, err, strings.TrimSpace(res2.Stderr))
			}
		}
		if !reprobeOK(ctx, exec, tool, platform, "") {
			return false, act, fmt.Errorf("dnf install %s finished but %s is still not satisfied", pkg, req.Name)
		}
		return true, act, nil
	}
	return false, act, fmt.Errorf("unknown source %q", source)
}

func reprobeOK(ctx context.Context, exec node.Executor, tool Tool, platform, installedPath string) bool {
	p := Probe(ctx, exec, tool, platform)
	if p.Status == StatusOK {
		return true
	}
	// A binary installed into a custom --install-dir is not on PATH yet, so
	// probe the installed destination directly instead of reporting failure.
	if installedPath == "" {
		return false
	}
	found, ver, err := toolVersion(ctx, exec, installedPath, tool.Spec.VersionArgs, tool.Spec.VersionPattern)
	if err != nil || !found || ver == "" || ver == "unknown" {
		return false
	}
	return tool.Requirement.MinVersion == "" || VersionCompare(ver, tool.Requirement.MinVersion) >= 0
}

func proxyEnv(extra map[string]string) map[string]string {
	env := map[string]string{}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var downloadClient = &http.Client{Timeout: 5 * time.Minute}

func downloadVerified(ctx context.Context, url, wantSha, tokenEnv string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	tok := ""
	if tokenEnv != "" {
		tok = os.Getenv(tokenEnv)
	}
	if tok == "" {
		tok = os.Getenv("GITHUB_TOKEN")
	}
	if tok != "" && strings.Contains(url, "github.com") {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	tmp, err := os.CreateTemp("", "snc-deps-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", err
	}
	_ = tmp.Close()
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, wantSha) {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("checksum mismatch for %s: got %s, want %s", filepath.Base(url), got, wantSha)
	}
	return tmp.Name(), nil
}

// Ensure errors import is used when callers wrap errors.
var _ = errors.New
