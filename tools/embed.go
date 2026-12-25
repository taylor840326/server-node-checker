// Package tools embeds the external-tool manifest used by pkg/deps.
//
// The manifest lives at tools/manifest.json so that it sits next to the
// tool build scripts and is updated in the same place that publishes the
// tool release assets (docs/architecture/architecture.md §9.1).
package tools

import _ "embed"

// ManifestJSON is the raw embedded tools manifest.
//
//go:embed manifest.json
var ManifestJSON []byte
