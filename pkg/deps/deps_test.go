package deps

import (
	"reflect"
	"testing"

	"github.com/taylor840326/server-node-checker/pkg/plugin"
)

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.18.02", "0.18.02", 0},
		{"0.18.02", "0.18.0", 1},
		{"0.17.0", "0.18.02", -1},
		{"1.2.3", "1.2.3-rc1", 0},
		{"2.0", "10.0", -1},
		{"1", "1.0.0", 0},
	}
	for _, c := range cases {
		got := VersionCompare(c.a, c.b)
		switch {
		case c.want < 0 && got >= 0, c.want > 0 && got <= 0, c.want == 0 && got != 0:
			t.Errorf("VersionCompare(%q, %q) = %d, want sign %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSplitVersion(t *testing.T) {
	if got := splitVersion("v0.18.02"); !reflect.DeepEqual(got, []int{0, 18, 2}) {
		t.Errorf("splitVersion = %v", got)
	}
	if got := splitVersion("1.2.3-beta"); len(got) != 3 || got[2] != 3 {
		t.Errorf("splitVersion prerelease = %v", got)
	}
}

func TestPlatformSupported(t *testing.T) {
	req := plugin.Requirement{Name: "stress-ng", MinVersion: "0.18.0", Platforms: []string{"linux/amd64", "linux/arm64"}}
	if !PlatformSupported(req, "linux/amd64") || !PlatformSupported(req, "linux/arm64") {
		t.Error("declared platforms should be supported")
	}
	if PlatformSupported(req, "darwin/arm64") {
		t.Error("undeclared platform should not be supported")
	}
	// Empty Platforms means "no restriction".
	req.Platforms = nil
	if !PlatformSupported(req, "windows/amd64") || !PlatformSupported(req, "linux/amd64") {
		t.Error("empty platforms should support every platform")
	}
}

func TestCollect(t *testing.T) {
	descs := []plugin.Descriptor{
		{Name: "cpu", Requirements: []plugin.Requirement{
			{Name: "stress-ng", MinVersion: "0.18.0", Apt: "stress-ng", Dnf: "stress-ng"},
			{Name: "hwloc", MinVersion: "2.0.0", Apt: "hwloc", Dnf: "hwloc"},
		}},
		{Name: "memory", Requirements: []plugin.Requirement{
			{Name: "stress-ng", MinVersion: "0.19.0", Apt: "stress-ng", Dnf: "stress-ng"},
			{Name: "stress-ng", MinVersion: "0.18.5", Apt: "stress-ng"},
		}},
	}
	got := Collect(descs)
	if len(got) != 2 {
		t.Fatalf("Collect returned %d requirements: %+v", len(got), got)
	}
	// Requirement with highest MinVersion wins for a duplicate name.
	var stress plugin.Requirement
	for _, r := range got {
		if r.Name == "stress-ng" {
			stress = r
		}
	}
	if stress.MinVersion != "0.19.0" {
		t.Errorf("stress-ng minVersion = %q, want 0.19.0", stress.MinVersion)
	}
}

func TestAssetURLAndSha(t *testing.T) {
	m, err := LoadManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Tools) == 0 {
		t.Fatal("embedded manifest has no tools")
	}
	spec, ok := m.Tools["stress-ng"]
	if !ok {
		t.Fatal("manifest has no stress-ng entry")
	}
	for _, platform := range []string{"linux/amd64", "linux/arm64"} {
		if spec.Assets[platform] == "" {
			t.Errorf("stress-ng %s has no release asset name", platform)
		}
		// AssetURL is only emitted for platforms with a pinned checksum.
		if spec.Sha256[platform] == "" {
			if AssetURL("stress-ng", platform) != "" {
				t.Errorf("unpinned checksum %s should yield no URL", platform)
			}
		} else if AssetURL("stress-ng", platform) == "" {
			t.Errorf("pinned %s should yield a URL", platform)
		}
	}
	if AssetURL("no-such-tool", "linux/amd64") != "" {
		t.Error("unknown tool should have no asset URL")
	}
}

func TestEffectivePlatformTitle(t *testing.T) {
	if got := EffectivePlatformTitle("n1", "linux/amd64"); got != "n1 (linux/amd64)" {
		t.Errorf("effective platform title = %q", got)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"plain":      "'plain'",
		"with space": "'with space'",
		"it's":       `'it'\''s'`,
		"":           "''",
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProxyEnv(t *testing.T) {
	got := proxyEnv(map[string]string{"HTTP_PROXY": "http://p:1"})
	if got["HTTP_PROXY"] != "http://p:1" {
		t.Errorf("proxyEnv = %v", got)
	}
}
