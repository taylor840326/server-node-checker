// Package updatecheck checks GitHub Releases for a newer snc version.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// Repository is the GitHub repository that publishes snc releases.
	Repository = "taylor840326/server-node-checker"
	// CacheTTL is how long a stored check result is reused without network.
	CacheTTL = 24 * time.Hour
	// NetworkTimeout bounds a single update check request.
	NetworkTimeout = 1500 * time.Millisecond
	// DisableEnv disables automatic update notices when set to a true value.
	DisableEnv = "SNC_NO_UPDATE_CHECK"
)

var releasesLatestURL = "https://api.github.com/repos/" + Repository + "/releases/latest"

var httpClient = &http.Client{Timeout: NetworkTimeout}

// release is the subset of the GitHub Releases API response we need.
type release struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

// cacheFile is the on-disk update check cache.
type cacheFile struct {
	CheckedAt     time.Time `json:"checkedAt"`
	LatestVersion string    `json:"latestVersion,omitempty"`
	ReleaseURL    string    `json:"releaseUrl,omitempty"`
}

// Result describes the outcome of an update check.
type Result struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	CheckedAt       string `json:"checkedAt,omitempty"`
	Source          string `json:"source,omitempty"`
}

// Disabled reports whether automatic update checks are disabled by env.
func Disabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(DisableEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// CachePath returns the update check cache path:
// $XDG_CACHE_HOME/snc/update-check.json or the OS user cache dir.
func CachePath() (string, error) {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "snc", "update-check.json"), nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "snc", "update-check.json"), nil
}

// Check checks for a newer release. With force=false it reuses a cache entry
// younger than CacheTTL and never returns an error (failures are silent and
// cached as "no result"). With force=true it always queries GitHub and
// returns errors to the caller.
func Check(ctx context.Context, current string, force bool) (Result, error) {
	now := time.Now()
	if !force {
		if c, ok := readCache(); ok && now.Sub(c.CheckedAt) < CacheTTL {
			return resultFromCache(c, current), nil
		}
	}
	rel, err := fetchLatest(ctx, current)
	if err != nil {
		if force {
			return Result{CurrentVersion: current, Source: "none"}, err
		}
		// Remember the failed attempt so offline hosts do not block every
		// command for the timeout window.
		_ = writeCache(cacheFile{CheckedAt: now})
		return Result{CurrentVersion: current, Source: "none"}, nil
	}
	latest := strings.TrimSpace(rel.TagName)
	url := strings.TrimSpace(rel.HTMLURL)
	if url == "" {
		url = "https://github.com/" + Repository + "/releases/tag/" + latest
	}
	_ = writeCache(cacheFile{CheckedAt: now, LatestVersion: latest, ReleaseURL: url})
	res, cmpErr := buildResult(current, latest, url, now, "network")
	if cmpErr != nil {
		if force {
			return Result{CurrentVersion: current, Source: "none"}, cmpErr
		}
		return Result{CurrentVersion: current, Source: "none"}, nil
	}
	return res, nil
}

func resultFromCache(c cacheFile, current string) Result {
	res := Result{
		CurrentVersion: current,
		CheckedAt:      c.CheckedAt.UTC().Format(time.RFC3339),
		Source:         "cache",
	}
	if c.LatestVersion == "" {
		res.Source = "none"
		return res
	}
	built, err := buildResult(current, c.LatestVersion, c.ReleaseURL, c.CheckedAt, "cache")
	if err != nil {
		res.Source = "none"
		return res
	}
	return built
}

func buildResult(current, latest, releaseURL string, checkedAt time.Time, source string) (Result, error) {
	cmp, err := Compare(current, latest)
	if err != nil {
		return Result{}, err
	}
	return Result{
		CurrentVersion:  current,
		LatestVersion:   latest,
		UpdateAvailable: cmp < 0,
		ReleaseURL:      releaseURL,
		CheckedAt:       checkedAt.UTC().Format(time.RFC3339),
		Source:          source,
	}, nil
}

func fetchLatest(ctx context.Context, current string) (release, error) {
	ctx, cancel := context.WithTimeout(ctx, NetworkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesLatestURL, nil)
	if err != nil {
		return release{}, fmt.Errorf("update check: %w", err)
	}
	req.Header.Set("User-Agent", "snc/"+current)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return release{}, fmt.Errorf("update check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return release{}, fmt.Errorf("update check: GitHub API returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return release{}, fmt.Errorf("update check: read response: %w", err)
	}
	var rel release
	if err := json.Unmarshal(body, &rel); err != nil {
		return release{}, fmt.Errorf("update check: decode response: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return release{}, errors.New("update check: release response has no tag_name")
	}
	return rel, nil
}

func readCache() (cacheFile, bool) {
	path, err := CachePath()
	if err != nil {
		return cacheFile{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cacheFile{}, false
	}
	var c cacheFile
	if err := json.Unmarshal(data, &c); err != nil || c.CheckedAt.IsZero() {
		return cacheFile{}, false
	}
	return c, true
}

func writeCache(c cacheFile) error {
	path, err := CachePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".update-check-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

var semverRe = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

type semver struct {
	major, minor, patch int
	pre                 []string
}

func parseSemver(s string) (semver, error) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return semver{}, fmt.Errorf("invalid semantic version %q", s)
	}
	var v semver
	var err error
	if v.major, err = strconv.Atoi(m[1]); err != nil {
		return semver{}, fmt.Errorf("invalid semantic version %q", s)
	}
	if v.minor, err = strconv.Atoi(m[2]); err != nil {
		return semver{}, fmt.Errorf("invalid semantic version %q", s)
	}
	if v.patch, err = strconv.Atoi(m[3]); err != nil {
		return semver{}, fmt.Errorf("invalid semantic version %q", s)
	}
	if m[4] != "" {
		v.pre = strings.Split(m[4], ".")
		for _, id := range v.pre {
			if id == "" {
				return semver{}, fmt.Errorf("invalid semantic version %q", s)
			}
		}
	}
	return v, nil
}

// Compare compares two semantic versions. It returns -1 if current < latest,
// 0 if equal and 1 if current > latest.
func Compare(current, latest string) (int, error) {
	a, err := parseSemver(current)
	if err != nil {
		return 0, fmt.Errorf("current version: %w", err)
	}
	b, err := parseSemver(latest)
	if err != nil {
		return 0, fmt.Errorf("latest version: %w", err)
	}
	for _, pair := range [][2]int{{a.major, b.major}, {a.minor, b.minor}, {a.patch, b.patch}} {
		if pair[0] < pair[1] {
			return -1, nil
		}
		if pair[0] > pair[1] {
			return 1, nil
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0, nil
	case len(a.pre) == 0:
		return 1, nil
	case len(b.pre) == 0:
		return -1, nil
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, y := a.pre[i], b.pre[i]
		xn, xerr := strconv.Atoi(x)
		yn, yerr := strconv.Atoi(y)
		switch {
		case xerr == nil && yerr == nil:
			if xn < yn {
				return -1, nil
			}
			if xn > yn {
				return 1, nil
			}
		case xerr == nil:
			return -1, nil
		case yerr == nil:
			return 1, nil
		default:
			if x < y {
				return -1, nil
			}
			if x > y {
				return 1, nil
			}
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1, nil
	case len(a.pre) > len(b.pre):
		return 1, nil
	}
	return 0, nil
}

// Notice returns the one-line automatic upgrade notice, or "" when the
// current version is up to date.
func Notice(res Result) string {
	if !res.UpdateAvailable || res.LatestVersion == "" {
		return ""
	}
	msg := fmt.Sprintf("snc: new version %s is available (current %s); upgrade with 'snc version --upgrade'", res.LatestVersion, res.CurrentVersion)
	if res.ReleaseURL != "" {
		msg += " or see " + res.ReleaseURL
	}
	return msg
}
