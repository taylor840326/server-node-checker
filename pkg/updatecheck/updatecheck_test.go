package updatecheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		current, latest string
		want            int
		wantErr         bool
	}{
		{"v0.6.1", "v0.6.1", 0, false},
		{"v0.6.1", "v0.6.2", -1, false},
		{"v0.6.1", "v0.7.0", -1, false},
		{"v0.7.0", "v0.6.9", 1, false},
		{"v0.6.1", "0.6.2", -1, false},
		{"v0.6.1-dev", "v0.6.1", -1, false},
		{"v0.6.1", "v0.6.1-dev", 1, false},
		{"v0.6.1-rc.1", "v0.6.1-rc.2", -1, false},
		{"v0.6.1-rc.2", "v0.6.1-rc.10", -1, false},
		{"v0.6.1-rc.2", "v0.6.1", -1, false},
		{"v0.6.1+meta", "v0.6.1", 0, false},
		{"dev", "v0.6.2", 0, true},
		{"v0.6.1", "not-a-version", 0, true},
	}
	for _, tc := range cases {
		got, err := Compare(tc.current, tc.latest)
		if (err != nil) != tc.wantErr {
			t.Errorf("Compare(%q,%q) err=%v wantErr=%v", tc.current, tc.latest, err, tc.wantErr)
			continue
		}
		if err == nil && got != tc.want {
			t.Errorf("Compare(%q,%q)=%d want %d", tc.current, tc.latest, got, tc.want)
		}
	}
}

func TestCachePathAndDisabled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	p, err := CachePath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "snc", "update-check.json"); p != want {
		t.Errorf("CachePath=%q want %q", p, want)
	}
	for _, v := range []string{"1", "true", "YES", "on"} {
		t.Setenv(DisableEnv, v)
		if !Disabled() {
			t.Errorf("Disabled() false for %q", v)
		}
	}
	for _, v := range []string{"", "0", "false", "no"} {
		t.Setenv(DisableEnv, v)
		if Disabled() {
			t.Errorf("Disabled() true for %q", v)
		}
	}
}

func TestNotice(t *testing.T) {
	res := Result{CurrentVersion: "v0.6.1", LatestVersion: "v0.6.2", UpdateAvailable: true, ReleaseURL: "https://example.test/r"}
	msg := Notice(res)
	for _, want := range []string{"v0.6.2", "v0.6.1", "snc version --upgrade", "https://example.test/r"} {
		if !strings.Contains(msg, want) {
			t.Errorf("Notice=%q missing %q", msg, want)
		}
	}
	if Notice(Result{CurrentVersion: "v0.6.1", LatestVersion: "v0.6.1"}) != "" {
		t.Error("Notice should be empty when up to date")
	}
}

func newLatestServer(t *testing.T, status int, tag string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if status != http.StatusOK {
			http.Error(w, "boom", status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": tag,
			"html_url": "https://github.com/" + Repository + "/releases/tag/" + tag,
		})
	}))
	t.Cleanup(srv.Close)
	oldURL, oldClient := releasesLatestURL, httpClient
	releasesLatestURL = srv.URL + "/releases/latest"
	httpClient = srv.Client()
	t.Cleanup(func() { releasesLatestURL, httpClient = oldURL, oldClient })
	return srv, &hits
}

func TestCheckForceThenCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	_, hits := newLatestServer(t, http.StatusOK, "v0.6.2")

	res, err := Check(context.Background(), "v0.6.1", true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.UpdateAvailable || res.LatestVersion != "v0.6.2" || res.Source != "network" {
		t.Fatalf("unexpected force result: %+v", res)
	}
	if res.ReleaseURL == "" || res.CheckedAt == "" {
		t.Fatalf("missing release url / checkedAt: %+v", res)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits=%d want 1", hits.Load())
	}

	cached, err := Check(context.Background(), "v0.6.1", false)
	if err != nil {
		t.Fatal(err)
	}
	if !cached.UpdateAvailable || cached.Source != "cache" {
		t.Fatalf("unexpected cached result: %+v", cached)
	}
	if hits.Load() != 1 {
		t.Fatalf("cache should avoid network; hits=%d", hits.Load())
	}

	// A cached check also answers correctly when the current version is the latest.
	upToDate, err := Check(context.Background(), "v0.6.2", false)
	if err != nil {
		t.Fatal(err)
	}
	if upToDate.UpdateAvailable || upToDate.Source != "cache" {
		t.Fatalf("unexpected up-to-date cached result: %+v", upToDate)
	}

	// An expired cache entry triggers a fresh network check.
	c, ok := readCache()
	if !ok {
		t.Fatal("expected cache file")
	}
	c.CheckedAt = time.Now().Add(-CacheTTL - time.Minute)
	if err := writeCache(c); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(context.Background(), "v0.6.1", false); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expired cache should re-query; hits=%d", hits.Load())
	}
}

func TestCheckFailureIsSilentAndCached(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	_, hits := newLatestServer(t, http.StatusInternalServerError, "")

	res, err := Check(context.Background(), "v0.6.1", false)
	if err != nil {
		t.Fatalf("non-forced check must not return an error: %v", err)
	}
	if res.UpdateAvailable || res.Source != "none" {
		t.Fatalf("unexpected failure result: %+v", res)
	}
	if _, err := Check(context.Background(), "v0.6.1", false); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("failed attempt should be cached; hits=%d", hits.Load())
	}
	if _, err := Check(context.Background(), "v0.6.1", true); err == nil {
		t.Fatal("forced check should return the network error")
	}
	if hits.Load() != 2 {
		t.Fatalf("forced check should bypass cache; hits=%d", hits.Load())
	}
}

func TestCheckInvalidLatestIsCachedAsNoResult(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	newLatestServer(t, http.StatusOK, "not-a-version")
	res, err := Check(context.Background(), "v0.6.1", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.UpdateAvailable || res.LatestVersion != "" || res.Source != "none" {
		t.Fatalf("unexpected result for invalid latest tag: %+v", res)
	}
}

/* ---------- upgrade tests ---------- */

type upgradeFixture struct {
	exePath     string
	oldContent  []byte
	blob        []byte
	hitsLatest  atomic.Int32
	hitsSums    atomic.Int32
	hitsBinary  atomic.Int32
	checksums   string
	failSums    int
	failBinary  int
	latestTag   string
	exeMode     os.FileMode
	releasesURL string
}

func setupUpgradeFixture(t *testing.T, mutate func(f *upgradeFixture)) *upgradeFixture {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir := t.TempDir()
	exe := filepath.Join(dir, "snc")
	f := &upgradeFixture{
		exePath:    exe,
		oldContent: []byte("old-snc-binary"),
		blob:       append([]byte("\x7fELF"), []byte("new-snc-binary-payload")...),
		latestTag:  "v0.6.2",
		exeMode:    0o750,
	}
	sum := sha256.Sum256(f.blob)
	f.checksums = hex.EncodeToString(sum[:]) + "  snc-linux-amd64\n"
	if mutate != nil {
		mutate(f)
	}
	if err := os.WriteFile(exe, f.oldContent, f.exeMode); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/releases/latest":
			f.hitsLatest.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": f.latestTag})
		case r.URL.Path == "/download/"+f.latestTag+"/SHA256SUMS":
			f.hitsSums.Add(1)
			if f.failSums != 0 {
				http.Error(w, "nope", f.failSums)
				return
			}
			_, _ = w.Write([]byte(f.checksums))
		case r.URL.Path == "/download/"+f.latestTag+"/snc-linux-amd64":
			f.hitsBinary.Add(1)
			if f.failBinary != 0 {
				http.Error(w, "nope", f.failBinary)
				return
			}
			_, _ = w.Write(f.blob)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	f.releasesURL = srv.URL + "/releases/latest"
	oldLatest, oldBase, oldHC, oldDC := releasesLatestURL, releaseDownloadBase, httpClient, downloadClient
	oldGOOS, oldGOARCH, oldExe := upgradeGOOS, upgradeGOARCH, currentExecutable
	releasesLatestURL = f.releasesURL
	releaseDownloadBase = srv.URL + "/download"
	httpClient = srv.Client()
	downloadClient = srv.Client()
	upgradeGOOS, upgradeGOARCH = "linux", "amd64"
	currentExecutable = func() (string, error) { return f.exePath, nil }
	t.Cleanup(func() {
		releasesLatestURL, releaseDownloadBase, httpClient, downloadClient = oldLatest, oldBase, oldHC, oldDC
		upgradeGOOS, upgradeGOARCH, currentExecutable = oldGOOS, oldGOARCH, oldExe
	})
	return f
}

func assertUnchanged(t *testing.T, f *upgradeFixture) {
	t.Helper()
	got, err := os.ReadFile(f.exePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(f.oldContent) {
		t.Errorf("existing binary was modified: %q", got)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(f.exePath), ".snc-upgrade-*"))
	if len(matches) != 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
}

func TestUpgradeSuccessReplacesBinaryAtomically(t *testing.T) {
	f := setupUpgradeFixture(t, nil)
	res, err := Upgrade(context.Background(), "v0.6.1")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Upgraded || res.InstallPath != f.exePath || res.LatestVersion != "v0.6.2" || !res.UpdateAvailable {
		t.Fatalf("unexpected upgrade result: %+v", res)
	}
	got, err := os.ReadFile(f.exePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(f.blob) {
		t.Errorf("binary content not replaced")
	}
	st, err := os.Stat(f.exePath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != f.exeMode {
		t.Errorf("mode=%o want %o (preserved)", st.Mode().Perm(), f.exeMode)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(f.exePath), ".snc-upgrade-*"))
	if len(matches) != 0 {
		t.Errorf("temporary files left behind: %v", matches)
	}
	if f.hitsLatest.Load() != 1 || f.hitsSums.Load() != 1 || f.hitsBinary.Load() != 1 {
		t.Errorf("unexpected request counts latest=%d sums=%d binary=%d", f.hitsLatest.Load(), f.hitsSums.Load(), f.hitsBinary.Load())
	}
}

func TestUpgradeAlreadyLatestIsNoOp(t *testing.T) {
	f := setupUpgradeFixture(t, func(f *upgradeFixture) { f.latestTag = "v0.6.1" })
	res, err := Upgrade(context.Background(), "v0.6.1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Upgraded || res.UpdateAvailable {
		t.Fatalf("unexpected result: %+v", res)
	}
	if f.hitsSums.Load() != 0 || f.hitsBinary.Load() != 0 {
		t.Errorf("should not download when already latest")
	}
	assertUnchanged(t, f)
}

func TestUpgradeFailurePathsKeepOldBinary(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(f *upgradeFixture)
		wantErr string
	}{
		{"checksum mismatch", func(f *upgradeFixture) {
			f.checksums = strings.Repeat("0", 64) + "  snc-linux-amd64\n"
		}, "checksum mismatch"},
		{"missing checksum entry", func(f *upgradeFixture) {
			f.checksums = strings.Repeat("a", 64) + "  snc-linux-arm64\n"
		}, "no entry"},
		{"invalid checksum format", func(f *upgradeFixture) {
			f.checksums = "zzzz  snc-linux-amd64\n"
		}, "no entry"},
		{"checksums http error", func(f *upgradeFixture) {
			f.failSums = http.StatusInternalServerError
		}, "HTTP 500"},
		{"binary http error", func(f *upgradeFixture) {
			f.failBinary = http.StatusNotFound
		}, "HTTP 404"},
		{"not an elf", func(f *upgradeFixture) {
			f.blob = []byte("<html>not a binary</html>")
			sum := sha256.Sum256(f.blob)
			f.checksums = hex.EncodeToString(sum[:]) + "  snc-linux-amd64\n"
		}, "not a Linux ELF binary"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := setupUpgradeFixture(t, tc.mutate)
			res, err := Upgrade(context.Background(), "v0.6.1")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err=%v want contains %q", err, tc.wantErr)
			}
			if res.Upgraded {
				t.Fatalf("Upgraded should be false on error")
			}
			assertUnchanged(t, f)
		})
	}
}

func TestUpgradeReleaseCheckFailureKeepsOld(t *testing.T) {
	f := setupUpgradeFixture(t, nil)
	oldURL, oldClient := releasesLatestURL, httpClient
	releasesLatestURL = "http://127.0.0.1:1/unreachable"
	httpClient = &http.Client{Timeout: 100 * time.Millisecond}
	t.Cleanup(func() { releasesLatestURL, httpClient = oldURL, oldClient })
	if _, err := Upgrade(context.Background(), "v0.6.1"); err == nil {
		t.Fatal("expected error when release check fails")
	}
	if f.hitsSums.Load() != 0 {
		t.Error("must not download after failed release check")
	}
	assertUnchanged(t, f)
}

func TestUpgradeUnsupportedPlatforms(t *testing.T) {
	if _, err := upgradeAssetName("darwin", "arm64"); err == nil || !strings.Contains(err.Error(), "only supported on Linux") {
		t.Errorf("darwin error=%v", err)
	}
	if _, err := upgradeAssetName("linux", "386"); err == nil || !strings.Contains(err.Error(), "no prebuilt binary for linux/386") {
		t.Errorf("linux/386 error=%v", err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		name, err := upgradeAssetName("linux", arch)
		if err != nil || name != "snc-linux-"+arch {
			t.Errorf("upgradeAssetName(linux,%s)=%q,%v", arch, name, err)
		}
	}
}

func TestUpgradePermissionErrorHintsSudo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root; directory permissions are not enforced")
	}
	f := setupUpgradeFixture(t, nil)
	dir := filepath.Dir(f.exePath)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	_, err := Upgrade(context.Background(), "v0.6.1")
	if err == nil || !strings.Contains(err.Error(), "sudo snc version --upgrade") {
		t.Fatalf("err=%v want sudo hint", err)
	}
	_ = os.Chmod(dir, 0o755)
	assertUnchanged(t, f)
}

func TestChecksumForFormats(t *testing.T) {
	h := strings.Repeat("a", 64)
	sums := []byte("deadbeef  other\n" + strings.ToUpper(h) + " *snc-linux-amd64\n")
	got, ok := checksumFor(sums, "snc-linux-amd64")
	if !ok || got != h {
		t.Errorf("checksumFor = %q, %v; want %q,true", got, ok, h)
	}
	if _, ok := checksumFor(sums, "snc-linux-arm64"); ok {
		t.Error("unexpected match for arm64")
	}
	if _, ok := checksumFor([]byte(fmt.Sprintf("short  snc-linux-amd64\n")), "snc-linux-amd64"); ok {
		t.Error("invalid digest length must not match")
	}
}
