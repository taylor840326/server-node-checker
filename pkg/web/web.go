// Package web embeds the live web console assets served by the HTTP API.
package web

import _ "embed"

// IndexHTML is the single-page web console (English UI, no external assets).
//
//go:embed index.html
var IndexHTML []byte
