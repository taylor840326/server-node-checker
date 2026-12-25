// Package version carries build-time version metadata for snc.
package version

import (
	"fmt"
	"runtime"
)

// These variables are overridden at build time via -ldflags "-X".
var (
	Version   = "v0.4.0-dev"
	Commit    = "unknown"
	BuildDate = "unknown"
)

// Platform returns runtime.GOOS + "/" + runtime.GOARCH.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// GoVersion returns the Go runtime version the binary was built with.
func GoVersion() string { return runtime.Version() }

// Info is the machine-readable form of `snc version --json`.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
	Platform  string `json:"platform"`
}

// Get returns the current build info.
func Get() Info {
	return Info{Version: Version, Commit: Commit, BuildDate: BuildDate, GoVersion: GoVersion(), Platform: Platform()}
}

// String renders the human-readable one-line version.
func String() string {
	return fmt.Sprintf("snc %s (commit %s, built %s, %s %s)", Version, Commit, BuildDate, GoVersion(), Platform())
}
