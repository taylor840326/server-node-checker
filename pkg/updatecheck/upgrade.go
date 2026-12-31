package updatecheck

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// UpgradeResult describes the outcome of Upgrade.
type UpgradeResult struct {
	Result
	Upgraded    bool   `json:"upgraded"`
	InstallPath string `json:"installPath,omitempty"`
}

const (
	maxChecksumsSize = 1 << 20   // 1 MiB
	maxBinarySize    = 128 << 20 // 128 MiB
)

// These variables are overridable in tests.
var (
	releaseDownloadBase = "https://github.com/" + Repository + "/releases/download"
	downloadClient      = &http.Client{Timeout: 5 * time.Minute}
	currentExecutable   = os.Executable
	upgradeGOOS         = runtime.GOOS
	upgradeGOARCH       = runtime.GOARCH
)

var releaseTagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// Upgrade checks for the newest release and, when it is newer than current,
// downloads the matching Linux binary, verifies its SHA-256 against
// SHA256SUMS, and atomically replaces the currently running executable.
//
// The replacement is written to a temporary file next to the executable and
// renamed over it only after all checks pass, so a failed download or
// verification leaves the existing binary untouched. No backup file is kept.
func Upgrade(ctx context.Context, current string) (UpgradeResult, error) {
	res, err := Check(ctx, current, true)
	if err != nil {
		return UpgradeResult{Result: Result{CurrentVersion: current}}, err
	}
	out := UpgradeResult{Result: res}
	if !res.UpdateAvailable {
		return out, nil
	}
	exe, err := currentExecutable()
	if err != nil {
		return out, fmt.Errorf("locate current executable: %w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return out, fmt.Errorf("resolve current executable path: %w", err)
	}
	asset, err := upgradeAssetName(upgradeGOOS, upgradeGOARCH)
	if err != nil {
		return out, err
	}
	tag := strings.TrimSpace(res.LatestVersion)
	if !releaseTagRe.MatchString(tag) {
		return out, fmt.Errorf("release tag %q cannot be used for downloads", tag)
	}
	if res.ReleaseURL == "" {
		res.ReleaseURL = "https://github.com/" + Repository + "/releases/tag/" + tag
	}
	base := strings.TrimRight(releaseDownloadBase, "/") + "/" + tag
	checksumsURL := base + "/SHA256SUMS"
	binaryURL := base + "/" + asset
	downloadCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	sums, err := downloadFile(downloadCtx, checksumsURL, maxChecksumsSize)
	if err != nil {
		return out, fmt.Errorf("download %s: %w", checksumsURL, err)
	}
	want, ok := checksumFor(sums, asset)
	if !ok {
		return out, fmt.Errorf("download %s: SHA256SUMS has no entry for %s", checksumsURL, asset)
	}
	blob, err := downloadFile(downloadCtx, binaryURL, maxBinarySize)
	if err != nil {
		return out, fmt.Errorf("download %s: %w", binaryURL, err)
	}
	got := sha256.Sum256(blob)
	gotHex := hex.EncodeToString(got[:])
	if subtle.ConstantTimeCompare([]byte(want), []byte(gotHex)) != 1 {
		return out, fmt.Errorf("checksum mismatch for %s: got %s, want %s", asset, gotHex, want)
	}
	if len(blob) < 4 || string(blob[:4]) != "\x7fELF" {
		return out, fmt.Errorf("%s is not a Linux ELF binary", asset)
	}
	mode := os.FileMode(0o755)
	if st, serr := os.Stat(exe); serr == nil {
		mode = st.Mode().Perm()
	}
	if err := replaceExecutable(exe, blob, mode); err != nil {
		return out, err
	}
	out.Upgraded = true
	out.InstallPath = exe
	return out, nil
}

func upgradeAssetName(goos, goarch string) (string, error) {
	if goos != "linux" {
		return "", fmt.Errorf("self-upgrade is only supported on Linux (current platform is %s/%s); download the release manually: https://github.com/%s/releases", goos, goarch, Repository)
	}
	switch goarch {
	case "amd64", "arm64":
		return "snc-linux-" + goarch, nil
	default:
		return "", fmt.Errorf("self-upgrade has no prebuilt binary for linux/%s; download the release manually: https://github.com/%s/releases", goarch, Repository)
	}
}

func downloadFile(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "snc-upgrade")
	resp, err := downloadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}

// checksumFor extracts the lowercase hex SHA-256 for name from SHA256SUMS.
// It accepts both "sha  name" and "sha *name" forms.
func checksumFor(sums []byte, name string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		file := strings.TrimPrefix(fields[1], "*")
		if file != name {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != 64 {
			return "", false
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return "", false
		}
		return sum, true
	}
	return "", false
}

// replaceExecutable atomically replaces path with data, preserving mode.
func replaceExecutable(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".snc-upgrade-*.tmp")
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w%s", dir, err, sudoHint(err))
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(mode.Perm()); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("replace %s: %w%s", path, err, sudoHint(err))
	}
	return nil
}

func sudoHint(err error) string {
	if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS) {
		return " (try: sudo snc version --upgrade)"
	}
	return ""
}
