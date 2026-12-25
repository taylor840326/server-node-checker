package pluginrepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/version"
)

var httpClient = &http.Client{
	Timeout: 2 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		// Go drops Authorization on cross-host redirects; keep it only for
		// GitHub hosts (release asset redirects are presigned and need none).
		if tok := via[0].Header.Get("Authorization"); tok != "" {
			h := req.URL.Host
			if h == "github.com" || h == "api.github.com" || h == "raw.githubusercontent.com" {
				req.Header.Set("Authorization", tok)
			}
		}
		return nil
	},
}

// ErrFileNotFound reports that a repository does not contain a requested file.
var ErrFileNotFound = errors.New("repository file not found")

func repoToken(r Repo) string {
	if r.TokenEnv != "" {
		return os.Getenv(r.TokenEnv)
	}
	return os.Getenv("GITHUB_TOKEN")
}

// fetchRepoFile fetches one file from a repository (local or GitHub raw).
func fetchRepoFile(ctx context.Context, repo Repo, rel string) ([]byte, error) {
	ref, err := ParseRepo(repo.Repo)
	if err != nil {
		return nil, err
	}
	if ref.Kind == "local" {
		data, err := os.ReadFile(filepath.Join(ref.Dir, filepath.FromSlash(rel)))
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrFileNotFound, rel)
		}
		return data, err
	}
	branch := repo.Branch
	if branch == "" {
		branch = "main"
	}
	branches := []string{branch}
	if branch == "main" {
		branches = []string{"main", "master"}
	}
	token := repoToken(repo)
	var lastErr error
	for _, br := range branches {
		u := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", ref.Owner, ref.Name, br, rel)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "snc/"+version.Version)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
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
	if lastErr == nil {
		lastErr = fmt.Errorf("fetch %s: no branch matched", rel)
	}
	if strings.Contains(lastErr.Error(), "HTTP 404") {
		return nil, fmt.Errorf("%w: %v", ErrFileNotFound, lastErr)
	}
	return nil, lastErr
}

// assetSource resolves where a plugin asset can be downloaded from.
func assetSource(repo Repo, cat *Catalog, entry PluginEntry, platform string, a Asset) (source string, err error) {
	ref, err := ParseRepo(repo.Repo)
	if err != nil {
		return "", err
	}
	if ref.Kind == "local" {
		if a.URL != "" {
			if strings.HasPrefix(a.URL, "file://") {
				return strings.TrimPrefix(a.URL, "file://"), nil
			}
			if filepath.IsAbs(a.URL) {
				return a.URL, nil
			}
			return filepath.Join(ref.Dir, filepath.FromSlash(a.URL)), nil
		}
		return filepath.Join(ref.Dir, a.File), nil
	}
	if a.URL != "" {
		if !strings.HasPrefix(a.URL, "http://") && !strings.HasPrefix(a.URL, "https://") {
			return "", fmt.Errorf("plugin %q asset %s has unsupported url %q", entry.Name, platform, a.URL)
		}
		return a.URL, nil
	}
	if cat.ReleaseTag == "" {
		return "", fmt.Errorf("plugin %q asset %s: catalog has no releaseTag", entry.Name, platform)
	}
	return fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s", ref.Owner, ref.Name, cat.ReleaseTag, a.File), nil
}

// downloadSource reads an asset from an http(s) URL or a local path.
func downloadSource(ctx context.Context, source string, token string) ([]byte, error) {
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "snc/"+version.Version)
		if token != "" && strings.Contains(source, "github.com/") {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("download %s: HTTP %d", source, resp.StatusCode)
		}
		return io.ReadAll(resp.Body)
	}
	return os.ReadFile(source)
}
